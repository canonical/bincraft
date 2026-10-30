// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package registryproxy implements pkgproxy's container registry mirror
// side: a caching origin that speaks the read-only subset of the OCI
// distribution API (https://github.com/opencontainers/distribution-spec)
// a client needs to pull an image, so a Docker daemon can list pkgproxy
// in its "registry-mirrors" and share one persistent image cache instead
// of every machine re-downloading base images from Docker Hub. See
// docs/design/docker.md §19.
//
// Like internal/gomodproxy and unlike internal/proxy, it is a
// reverse-origin handler: the daemon addresses pkgproxy as a registry
// (origin-form GETs under "/v2/"), and a cache miss chains to a single
// fixed upstream registry. Docker rejects a registry mirror URL that has
// a path component, so unlike the other reverse-origin sides this one
// cannot live under a configurable base path; the gateway tells its
// traffic apart from the snap store's (which also uses "/v2/...") by
// path shape instead — see Matches.
//
// Only anonymous pulls of public images are supported: the handler
// answers the "/v2/" version check itself, so the client never sends
// credentials, and obtains its own anonymous pull token from the
// upstream registry's token service when fetching on a cache miss (see
// tokenSource). Everything is addressed by digest in the cache, so the
// content is immutable and verified on the way in; only tag -> digest
// resolution is mutable, and is revalidated after a TTL.
package registryproxy

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/fill"
	"gitlab.com/zygoon/pkgproxy/internal/flight"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// DefaultUpstream is the registry a Handler chains to unless configured
// otherwise: Docker Hub's registry endpoint, which is what a Docker
// daemon's "registry-mirrors" setting stands in for.
const DefaultUpstream = "https://registry-1.docker.io"

// DefaultRevalidateTTL is how long a tag -> digest resolution is served
// before being checked against the upstream registry again, mirroring
// the other sides' DefaultRevalidateTTL.
const DefaultRevalidateTTL = 5 * time.Minute

// apiVersionHeader and apiVersion identify a v2 registry in the response
// to the version check, which clients use to recognize one.
const (
	apiVersionHeader = "Docker-Distribution-API-Version"
	apiVersion       = "registry/2.0"
)

// Handler is the container registry mirror's http.Handler.
type Handler struct {
	Store store.Store
	// Upstream is the base URL of the registry this handler chains to
	// on a cache miss. Nil means DefaultUpstream.
	Upstream *url.URL
	// RevalidateTTL is how long a tag -> digest resolution is served
	// before being revalidated. Zero means DefaultRevalidateTTL.
	RevalidateTTL time.Duration

	// Offline, when on, freezes RevalidateTTL (see offline.Switch.TTL):
	// no entry is ever revalidated. The upstream itself is refused by the
	// Transport (or Dial) the caller built from the same Switch. Nil means
	// always online.
	Offline *offline.Switch
	// Transport is used for upstream and token fetches. Nil means
	// http.DefaultTransport.
	Transport http.RoundTripper
	// Now returns the current time; overridable for tests. Nil means
	// time.Now.
	Now func() time.Time
	// Logger receives diagnostic events. Nil means slog.Default().
	Logger *slog.Logger
	// Stats records blob cache hit/fetch counters for
	// internal/statsapi. Nil disables recording.
	Stats *stats.Recorder

	// tokens caches anonymous pull tokens obtained from the upstream
	// registry's token service (see upstreamDo).
	tokens tokenCache
	// group dedupes concurrent fetches of the same manifest or tag.
	group flight.Group[manifest]

	// fills are the blob fetches in progress (see serveFilled).
	fills fill.Group
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}

	return slog.Default()
}

// ServeHTTP dispatches one registry API request. Only GET and HEAD are
// meaningful for a pull-only mirror.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set(httpheader.Allow, httpheader.AllowGetHead)
		writeError(w, http.StatusMethodNotAllowed, errCodeUnsupported, logmsg.MethodNotAllowed)

		return
	}

	req, ok := parsePath(r.URL.Path)
	if !ok {
		writeError(w, http.StatusNotFound, errCodeNameUnknown, "unsupported registry API request")

		return
	}

	switch req.kind {
	case kindPing:
		h.servePing(w)
	case kindManifest:
		h.serveManifest(w, r, req)
	case kindBlob:
		h.serveBlob(w, r, req)
	case kindReferrers:
		h.serveReferrers(w, r, req)
	default:
		writeError(w, http.StatusNotFound, errCodeUnsupported, "not implemented")
	}
}

// servePing answers the "/v2/" version check with 200, so the client
// concludes this registry needs no authentication.
func (h *Handler) servePing(w http.ResponseWriter) {
	w.Header().Set(apiVersionHeader, apiVersion)
	w.Header().Set(httpheader.ContentType, httpheader.JSON)
	_, _ = w.Write([]byte("{}"))
}

// Registry API error codes used in error bodies.
const (
	errCodeNameUnknown     = "NAME_UNKNOWN"
	errCodeManifestUnknown = "MANIFEST_UNKNOWN"
	errCodeBlobUnknown     = "BLOB_UNKNOWN"
	errCodeUnsupported     = "UNSUPPORTED"
	errCodeUnavailable     = "UNAVAILABLE"
)

// writeError writes a registry API error response: a JSON body of the
// shape {"errors":[{"code":...,"message":...}]} that clients know how to
// report.
func writeError(w http.ResponseWriter, status int, code, message string) {
	type apiError struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}

	body, _ := json.Marshal(struct {
		Errors []apiError `json:"errors"`
	}{[]apiError{{code, message}}})

	w.Header().Set(apiVersionHeader, apiVersion)
	w.Header().Set(httpheader.ContentType, httpheader.JSON)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// writeUnavailable logs err, a failed upstream fetch of what, and answers
// the client with a 502.
func (h *Handler) writeUnavailable(w http.ResponseWriter, msg, what string, err error) {
	h.logger().Error(msg, logkey.Path, what, logkey.Error, err)
	writeError(w, http.StatusBadGateway, errCodeUnavailable, "upstream registry unavailable")
}
