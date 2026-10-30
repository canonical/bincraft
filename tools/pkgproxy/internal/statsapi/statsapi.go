// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package statsapi serves internal/stats's counters as a read-only JSON
// REST API, meant for a separate listener from the apt/snap traffic (see
// docs/design/stats.md) so a future write-capable admin surface
// (e.g. cache prune) never has to share a listener with untrusted client
// traffic.
package statsapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
)

// Prefix is the path every route of pkgproxy's own API starts with, on
// the stats socket and on the admin socket (internal/adminapi.Prefix) alike.
// It names pkgproxy so that a route never reads as one of the proxied
// protocols' own (the snap store serves /v1/, Docker /v2/).
const Prefix = "/pkgproxy/v1"

// Routes of the stats API.
const (
	// StatsPath reports the cache entries that saved the most bandwidth.
	StatsPath = Prefix + "/stats"
	// InfoPath reports how the running daemon is reachable (Info).
	InfoPath = Prefix + "/info"
)

// SinceReport wraps a windowed report with the actual since time used
// (see stats.Recorder.TopSinceByBytesSaved): Since may be later than the
// client's requested ?since= if that predated what the entries' ladders
// can answer exactly. Served in place of a bare stats.Entry array
// whenever ?since= is given.
type SinceReport struct {
	Since   time.Time     `json:"since"`
	Entries []stats.Entry `json:"entries"`
}

// parseSince reads an optional ?since= unix-seconds query param. ok is
// false when the param is absent — not an error, just "serve the
// all-time report" — and err is only non-nil when the param is present
// but malformed.
func parseSince(r *http.Request) (since time.Time, ok bool, err error) {
	v := r.URL.Query().Get("since")
	if v == "" {
		return time.Time{}, false, nil
	}

	sec, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return time.Time{}, false, l10n.D.Errorf("invalid since=%q: %w", v, err)
	}

	return time.Unix(sec, 0), true, nil
}

// defaultStatsLimit bounds /pkgproxy/v1/stats by default — "given there are so
// many" pool/**, module protocol, image-mirror, and container image blob
// objects a long-running cache accumulates, the report surfaces the
// heaviest few hundred rather than dumping everything.
const defaultStatsLimit = 200

// Info describes how the running daemon is reachable, served at /pkgproxy/v1/info
// so that pkgproxyctl's setup commands print instructions for the ports
// the daemon actually listens on rather than the built-in defaults.
type Info struct {
	// Addr is the daemon's -addr (apt, snap, go, and Docker clients).
	Addr string `json:"addr"`
	// LXDTLSAddr is the daemon's -lxd-tls-addr, or "off" when the LXD
	// HTTPS side is not served.
	LXDTLSAddr string `json:"lxd_tls_addr"`
	// SetupPage is whether the daemon serves its setup page at / on
	// Addr (-setup-page), which "pkgproxyctl open" opens.
	SetupPage bool `json:"setup_page"`
	// Version is the daemon's build version, which "pkgproxyctl version"
	// compares with its own.
	Version string `json:"version"`
	// Offline is the offline mode and the upstreams pkgproxy is leaving
	// alone, read on every request from Handler.Offline. Nil, and left
	// out, when the Handler has no Switch.
	Offline *offline.State `json:"offline,omitempty"`
}

// Handler serves the stats API. Every route is GET-only by construction:
// net/http's method-prefixed mux patterns ("GET /path") return 405 for any
// other method to the same path, so there's no separate check needed here
// to keep this a read-only surface.
type Handler struct {
	Recorder *stats.Recorder
	// Info is served at /pkgproxy/v1/info. Its Offline field is filled from
	// Offline at each request.
	Info Info
	// Offline is the daemon's offline switch, reported by /pkgproxy/v1/info. Nil
	// leaves the offline state out.
	Offline *offline.Switch

	muxOnce sync.Once
	mux     *http.ServeMux
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.serveMux().ServeHTTP(w, r)
}

func (h *Handler) serveMux() *http.ServeMux {
	h.muxOnce.Do(func() {
		mux := http.NewServeMux()
		mux.HandleFunc("GET "+StatsPath, h.serveStats)
		mux.HandleFunc("GET "+InfoPath, h.serveInfo)
		h.mux = mux
	})

	return h.mux
}

// serveStats returns the top-N (default defaultStatsLimit, ?limit=N to
// override) cache entries across every proxy (apt, snap, go modules, LXD
// images, Docker images) by bytes saved — see stats.Entry. With ?since=<unix-seconds>,
// returns a SinceReport windowed to activity since that time instead.
func (h *Handler) serveStats(w http.ResponseWriter, r *http.Request) {
	limit := defaultStatsLimit

	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}

	since, ok, err := parseSince(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	if ok {
		entries, actualSince := h.Recorder.TopSinceByBytesSaved(since, limit)
		if entries == nil {
			entries = []stats.Entry{}
		}

		writeJSON(w, SinceReport{Since: actualSince, Entries: entries})

		return
	}

	entries := h.Recorder.TopByBytesSaved(limit)
	if entries == nil {
		entries = []stats.Entry{}
	}

	writeJSON(w, entries)
}

// serveInfo returns h.Info, with the offline state as it is now.
func (h *Handler) serveInfo(w http.ResponseWriter, _ *http.Request) {
	info := h.Info

	if h.Offline != nil {
		state := h.Offline.State()
		info.Offline = &state
	}

	writeJSON(w, info)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set(httpheader.ContentType, httpheader.JSON)
	_ = json.NewEncoder(w).Encode(v)
}
