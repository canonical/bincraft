// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package adminapi serves pkgproxy's mutating control API: operations an
// operator (not a build container or apt/snap client) triggers, kept on
// its own local-only UNIX socket — separate from both the network-facing
// apt/snap/go/lxd traffic listener and the read-only stats socket (see
// internal/statsapi, whose "GET-only by construction" guarantee this
// package deliberately doesn't share a listener with). Every route is
// under Prefix: LXDProvisionPath writes and removes internal/lxdprovision's
// files on the caller's behalf, so `pkgproxyctl setup lxd`/`setup
// snapcraft` never needs root (see docs/design/build-containers.md
// §16.9); CachePath evicts one apt cache entry by URL, for `pkgproxyctl
// cache invalidate`; OfflinePath reads and flips offline mode.
package adminapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"sync"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/cachekey"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/lxdprovision"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// Prefix is the path every route of pkgproxy's own API starts with, here
// and on the stats socket (internal/statsapi.Prefix) alike.
const Prefix = "/pkgproxy/v1"

// Routes of the admin API.
const (
	// LXDProvisionPath writes (POST) and removes (DELETE) the host-side
	// files of the LXD profile.
	LXDProvisionPath = Prefix + "/lxd-provision"
	// CachePath evicts (DELETE) one apt cache entry by URL.
	CachePath = Prefix + "/cache"
	// OfflinePath reads (GET) and flips (PUT) offline mode.
	OfflinePath = Prefix + "/offline"
)

// Handler serves the admin API.
type Handler struct {
	// Logger receives one line per lxd-provision write/remove, so the
	// daemon's journal records whether the host-side files an LXD
	// profile's pre-start hook and disk devices point at were actually
	// (re)written — the difference between a successful setup and a
	// container that later fails LXC forkstart on a missing hook. May be
	// nil, in which case nothing is logged.
	Logger *slog.Logger

	// AptStore is the apt side's blob store (the same store.Store the
	// apt proxy.Handler uses), wired in so DELETE /pkgproxy/v1/cache can evict a
	// stale entry an operator names by URL — see pkgproxyctl's "cache
	// invalidate" subcommand. Nil disables the route (503), which only
	// happens in tests that don't need it.
	AptStore store.Store

	// Offline is the switch PUT /pkgproxy/v1/offline flips and GET /pkgproxy/v1/offline
	// reports, the same one the proxy's handlers consult (see
	// internal/offline). Nil disables the route (503).
	Offline *offline.Switch

	// OfflineStartMode is the mode the daemon started in: the mode it is
	// in again after a restart, unless PersistOffline kept a newer one.
	OfflineStartMode offline.Mode

	// PersistOffline, if not nil, keeps a mode set by PUT /pkgproxy/v1/offline
	// across restarts (in the snap, as the offline-mode snap option). Nil
	// means a mode set at run time lasts until the daemon restarts.
	PersistOffline func(context.Context, offline.Mode) error

	// AutoOffline is the -auto-offline trigger the daemon follows the
	// machine's network with ("network" or "airplane-mode"), or "off",
	// as the flag and the snap option spell it, reported by GET
	// /pkgproxy/v1/offline; "" is taken for "off".
	AutoOffline string

	// offlineMu serialises PUT /pkgproxy/v1/offline, so that the mode kept by
	// PersistOffline is the last one set. It guards restartMode.
	offlineMu sync.Mutex

	// restartMode is the mode the daemon starts in after a restart, once
	// PersistOffline has kept one; nil until then (OfflineStartMode).
	restartMode *offline.Mode

	muxOnce sync.Once
	mux     *http.ServeMux
}

// logKeyDir, logKeyError and logKeyCacheKey are the slog attribute keys
// the lxd-provision and cache-delete handlers log under — named
// constants so goconst doesn't flag the repeated literals across their
// success and failure lines.
const (
	logKeyDir      = "dir"
	logKeyError    = "error"
	logKeyCacheKey = "key"
	logKeyMode     = "mode"
)

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.serveMux().ServeHTTP(w, r)
}

func (h *Handler) serveMux() *http.ServeMux {
	h.muxOnce.Do(func() {
		mux := http.NewServeMux()
		mux.HandleFunc("POST "+LXDProvisionPath, h.serveLxdProvisionWrite)
		mux.HandleFunc("DELETE "+LXDProvisionPath, h.serveLxdProvisionRemove)
		mux.HandleFunc("DELETE "+CachePath, h.serveCacheDelete)
		mux.HandleFunc("GET "+OfflinePath, h.serveOfflineGet)
		mux.HandleFunc("PUT "+OfflinePath, h.serveOfflineSet)
		h.mux = mux
	})

	return h.mux
}

// lxdProvisionRequest is POST /pkgproxy/v1/lxd-provision's JSON body: the
// resolved host/port pkgproxy is reachable at from inside an LXD
// container — the same bridge address the `pkgproxyctl setup
// lxd`/`setup snapcraft` script asks LXD for and puts in
// environment.GOPROXY, passed through here rather than re-detected
// server-side so there's exactly one bridge detection path, not two
// that could disagree.
type lxdProvisionRequest struct {
	Host string `json:"host"`
	Port string `json:"port"`
}

// serveLxdProvisionWrite calls lxdprovision.WriteFiles with the
// request's host/port, logging the outcome so the daemon journal shows
// whether the provisioning files (notably the LXC pre-start hook an LXD
// profile references) were actually written — a silent failure here is
// what otherwise surfaces later as a container failing LXC forkstart on
// a missing hook.
func (h *Handler) serveLxdProvisionWrite(w http.ResponseWriter, r *http.Request) {
	var req lxdProvisionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body: "+err.Error(), http.StatusBadRequest)

		return
	}

	if req.Host == "" {
		http.Error(w, "host is required", http.StatusBadRequest)

		return
	}

	if err := lxdprovision.WriteFiles(req.Host, req.Port); err != nil {
		if h.Logger != nil {
			h.Logger.Error(i18n.MarkForTranslation("cannot write the LXD container configuration"), logKeyDir, lxdprovision.Dir(), logKeyError, err)
		}

		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if h.Logger != nil {
		h.Logger.Info(i18n.MarkForTranslation("LXD container configuration written"), logKeyDir, lxdprovision.Dir(), "hook", lxdprovision.HTTPSRewriteHookPath(), "host", req.Host, "port", req.Port)
	}

	w.Header().Set(httpheader.ContentType, httpheader.JSON)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("{}"))
}

// serveLxdProvisionRemove calls lxdprovision.RemoveAll, ignoring the
// request body (undo needs no parameters), logging the outcome like the
// write path.
func (h *Handler) serveLxdProvisionRemove(w http.ResponseWriter, _ *http.Request) {
	if err := lxdprovision.RemoveAll(); err != nil {
		if h.Logger != nil {
			h.Logger.Error(i18n.MarkForTranslation("cannot remove the LXD container configuration"), logKeyDir, lxdprovision.Dir(), logKeyError, err)
		}

		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if h.Logger != nil {
		h.Logger.Info(i18n.MarkForTranslation("LXD container configuration removed"), logKeyDir, lxdprovision.Dir())
	}

	w.Header().Set(httpheader.ContentType, httpheader.JSON)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("{}"))
}

// cacheDeleteRequest is DELETE /pkgproxy/v1/cache's JSON body: the exact URL a
// client would fetch through the apt proxy for the entry to evict —
// resolved into a cache key the same way cachekey.PathResolver resolves
// an incoming proxy request, so callers never need to know the internal
// key format.
type cacheDeleteRequest struct {
	URL string `json:"url"`
}

// serveCacheDelete resolves req.URL the same way the apt proxy.Handler
// would and deletes the resulting entry from AptStore — the operator
// escape hatch for a cached dists/**/Release/Packages/Sources (or
// pool/**) object that needs to go now, rather than waiting on
// RevalidateTTL or a suite's own Last-Modified to catch up. Store.Delete
// is a no-op on an already-missing key, so this is idempotent: deleting
// twice, or an entry that was never cached, both succeed.
func (h *Handler) serveCacheDelete(w http.ResponseWriter, r *http.Request) {
	if h.AptStore == nil {
		http.Error(w, "apt cache store not configured", http.StatusServiceUnavailable)

		return
	}

	var req cacheDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body: "+err.Error(), http.StatusBadRequest)

		return
	}

	if req.URL == "" {
		http.Error(w, "url is required", http.StatusBadRequest)

		return
	}

	u, err := url.Parse(req.URL)
	if err != nil {
		http.Error(w, "invalid url: "+err.Error(), http.StatusBadRequest)

		return
	}

	resolved, err := (cachekey.PathResolver{}).Resolve(u)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	if resolved.Policy == cachekey.PolicyPassthroughOnly {
		http.Error(w, "url has no dists/ or pool/ segment; nothing is cached for it", http.StatusBadRequest)

		return
	}

	if err := h.AptStore.Delete(r.Context(), resolved.Key); err != nil {
		if h.Logger != nil {
			h.Logger.Error(i18n.MarkForTranslation("cannot invalidate cache entry"), logKeyCacheKey, resolved.Key, logKeyError, err)
		}

		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if h.Logger != nil {
		h.Logger.Info(i18n.MarkForTranslation("cache entry invalidated"), logKeyCacheKey, resolved.Key)
	}

	w.Header().Set(httpheader.ContentType, httpheader.JSON)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("{}"))
}

// maxOfflineBody bounds the body of PUT /pkgproxy/v1/offline, which is a few bytes.
const maxOfflineBody = 1 << 10

// errOfflineNotConfigured is the 503 body of the offline routes when the
// Handler has no Switch.
const errOfflineNotConfigured = "offline switch not configured"

// OfflineState is the body of GET and PUT /pkgproxy/v1/offline responses and of
// PUT requests: the mode, spelled "never", "store-overloaded" or "offline",
// and, in responses, the upstream hosts a circuit breaker is not closed
// for, the mode the daemon will be in after a restart, whether a mode set
// at run time is kept across restarts, and, from a PUT, why the mode set
// could not be kept. The client (pkgproxyctl offline) uses the same type.
//
// Mode is the mode in effect. While the daemon is offline automatically,
// because the machine is (-auto-offline), Automatic says why ("no-network"
// or "airplane-mode") and ConfiguredMode is the mode that applies again
// once it is back; AutoOffline is the -auto-offline trigger, if any.
//
// A PUT sets the configured mode and ends an automatic override, unless
// KeepAutomatic is set: the snap's configure hook re-applies the offline
// mode setting with it, which must not undo what the machine's network
// decided.
type OfflineState struct {
	Mode           string                  `json:"mode"`
	ConfiguredMode string                  `json:"configured_mode,omitempty"`
	Automatic      string                  `json:"automatic,omitempty"`
	AutoOffline    string                  `json:"auto_offline"`
	KeepAutomatic  bool                    `json:"keep_automatic,omitempty"`
	Upstreams      []offline.UpstreamState `json:"upstreams,omitempty"`
	RestartMode    string                  `json:"restart_mode,omitempty"`
	Persistent     bool                    `json:"persistent,omitempty"`
	PersistError   string                  `json:"persist_error,omitempty"`
}

// serveOfflineGet reports the offline mode.
func (h *Handler) serveOfflineGet(w http.ResponseWriter, _ *http.Request) {
	if h.Offline == nil {
		http.Error(w, errOfflineNotConfigured, http.StatusServiceUnavailable)

		return
	}

	h.writeOfflineState(w)
}

// serveOfflineSet sets the offline mode, as the request body says:
// {"mode": "never"|"store-overloaded"|"offline"}, and "keep_automatic"
// (see OfflineState). Requests in flight finish normally.
func (h *Handler) serveOfflineSet(w http.ResponseWriter, r *http.Request) {
	if h.Offline == nil {
		http.Error(w, errOfflineNotConfigured, http.StatusServiceUnavailable)

		return
	}

	var req OfflineState

	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxOfflineBody))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid JSON body: "+err.Error(), http.StatusBadRequest)

		return
	}

	mode, err := offline.ParseMode(req.Mode)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	h.offlineMu.Lock()
	defer h.offlineMu.Unlock()

	if req.KeepAutomatic {
		h.Offline.SetConfiguredMode(mode)
	} else {
		h.Offline.SetMode(mode)
	}

	if h.Logger != nil {
		// Going offline is worth a warning; coming back is the normal state.
		level := slog.LevelInfo
		if mode == offline.ModeOffline {
			level = slog.LevelWarn
		}

		h.Logger.Log(r.Context(), level, i18n.MarkForTranslation("offline mode set"), logKeyMode, mode.String())
	}

	// The mode applies at once, whether or not it can be kept: a switch
	// that cannot be persisted still works until the next restart.
	var persistErr string

	if h.PersistOffline != nil {
		if err := h.PersistOffline(r.Context(), mode); err != nil {
			persistErr = err.Error()

			if h.Logger != nil {
				h.Logger.Warn(i18n.MarkForTranslation("cannot persist offline mode"), logKeyMode, mode.String(), logKeyError, err)
			}
		} else {
			h.restartMode = &mode
		}
	}

	h.writeOfflineStateLocked(w, persistErr)
}

func (h *Handler) writeOfflineState(w http.ResponseWriter) {
	h.offlineMu.Lock()
	defer h.offlineMu.Unlock()

	h.writeOfflineStateLocked(w, "")
}

// writeOfflineStateLocked writes the offline state, with persistErr, the
// reason the mode just set could not be kept, if any. It is called with
// offlineMu held.
func (h *Handler) writeOfflineStateLocked(w http.ResponseWriter, persistErr string) {
	restartMode := h.OfflineStartMode
	if h.restartMode != nil {
		restartMode = *h.restartMode
	}

	st := h.Offline.State()
	state := OfflineState{
		Mode:           st.Mode,
		ConfiguredMode: st.ConfiguredMode,
		Automatic:      st.Automatic,
		AutoOffline:    h.autoOffline(),
		Upstreams:      st.Upstreams,
		RestartMode:    restartMode.String(),
		Persistent:     h.PersistOffline != nil,
		PersistError:   persistErr,
	}

	w.Header().Set(httpheader.ContentType, httpheader.JSON)
	_ = json.NewEncoder(w).Encode(state)
}

// autoOffline is h.AutoOffline, "off" when it is not set.
func (h *Handler) autoOffline() string {
	if h.AutoOffline == "" {
		return autoOfflineOff
	}

	return h.AutoOffline
}

// autoOfflineOff is how -auto-offline, and the snap option, spell no
// trigger.
const autoOfflineOff = "off"
