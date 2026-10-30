// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package gateway combines the apt forward-proxy Handler
// (internal/proxy), the snap-store reverse-relay Handler
// (internal/snapproxy), the go module proxy Handler
// (internal/gomodproxy), and the LXD simplestreams image-mirror Handler
// (internal/lxdproxy), and the container registry mirror Handler
// (internal/registryproxy) onto a single listener, so all five can share
// one port instead of needing separate ones.
//
// apt and snap are normally dispatched by request-target shape. apt's
// forward-proxy traffic (CONNECT, or an absolute-URI request line like
// "GET http://deb.debian.org/... HTTP/1.1") is what net/http's server
// parses with a non-empty r.URL.Host. snapd's SNAPPY_FORCE_API_URL traffic
// normally uses origin-form ("GET /v2/snaps/info/hello HTTP/1.1").
//
// One exception is when snapd has both SNAPPY_FORCE_API_URL and its explicit
// proxy.http/proxy.https settings pointed at this pkgproxy instance. snapd
// then sends the pkgproxy store URL back through pkgproxy as an absolute-URI
// request. The fixed Snap API paths are recognized before the generic apt
// forward-proxy shape so this harmless double proxying still reaches Snap.
//
// go module proxy traffic is also origin-form, so it's told apart from
// snap's by a path-prefix check against GoBasePath instead: a module
// path's first path element is required by the GOPROXY protocol to
// contain a dot (it's a host name), so it can never collide with snap's
// fixed "/v2/..." paths.
//
// LXD's simplestreams traffic is dispatched the same way, via
// LxdBasePath: `lxc remote add ... --protocol=simplestreams` addresses
// pkgproxy with a fixed "/lxd/..." prefix (by convention, configurable),
// which collides with neither Go's dotted-first-segment rule nor Snap's
// fixed "/v2/..." paths.
//
// The container registry mirror is the exception to base-path dispatch:
// Docker refuses a registry mirror URL with a path component, so its
// "/v2/<name>/manifests/<ref>" and "/v2/<name>/blobs/<digest>" requests
// arrive at the root, where they share the "/v2/" prefix with the snap
// store's API. They are told apart by shape (registryproxy.Matches): no
// snap store path has a "manifests", "blobs" or "referrers" component.
//
// The snap store API is the only thing left under "/v2/" (and snapd also
// uses "/api/v1/" and "/v1/"), so Snap is dispatched to explicitly by
// those prefixes. A path no side claims gets a
// 404 from the gateway itself and is not relayed anywhere.
package gateway

import (
	"net/http"
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/registryproxy"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
)

// Handler names recorded with reqlog.SetHandler for the access log: the
// internal/stats entry types, so a log line and a stats row for the same
// traffic name it the same way.
const (
	NameApt    = stats.TypeApt
	NameSnap   = stats.TypeSnap
	NameGo     = stats.TypeGoMod
	NameLxd    = stats.TypeLxd
	NameDocker = stats.TypeDocker
)

// Handler dispatches each request to Apt, Docker, Go, Lxd, or Snap by
// request-target shape (see package doc). Apt and Snap must be set; Go/
// GoBasePath, Lxd/LxdBasePath and Docker may each be left zero to disable
// that side's dispatch entirely. Only "/v2/..." paths that are not
// registry-shaped reach Snap, so what a disabled side would have served
// is answered with 404, not relayed to the snap store.
type Handler struct {
	Apt  http.Handler
	Snap http.Handler
	Go   http.Handler
	// GoBasePath is the path prefix routed to Go, e.g. "/go" — matched
	// against the request path exactly or followed by "/".
	GoBasePath string
	Lxd        http.Handler
	// LxdBasePath is the path prefix routed to Lxd, e.g. "/lxd" —
	// matched against the request path exactly or followed by "/".
	LxdBasePath string
	// Docker serves container registry mirror requests, recognized by
	// registryproxy.Matches rather than a base path.
	Docker http.Handler
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, next := h.route(r)
	if name != "" {
		reqlog.SetHandler(r, name)
	}

	next.ServeHTTP(w, r)
}

// route picks the Handler for r, and its name for the access log.
func (h *Handler) route(r *http.Request) (string, http.Handler) {
	switch {
	case r.Method == http.MethodConnect:
		return NameApt, h.Apt
	case h.Go != nil && h.GoBasePath != "" && isUnderBasePath(r.URL.Path, h.GoBasePath):
		return NameGo, h.Go
	case h.Lxd != nil && h.LxdBasePath != "" && isUnderBasePath(r.URL.Path, h.LxdBasePath):
		return NameLxd, h.Lxd
	case h.Docker != nil && registryproxy.Matches(r.URL.Path):
		return NameDocker, h.Docker
	case isSnapPath(r.URL.Path):
		return NameSnap, h.Snap
	case r.URL.Host != "":
		return NameApt, h.Apt
	default:
		// No side claims the path. Answering it here, rather than
		// relaying it to the snap store as a catch-all, keeps a request
		// meant for a side that is disabled or misrouted from being sent
		// to an unrelated origin.
		return "", http.HandlerFunc(http.NotFound)
	}
}

// snapBasePaths are the path prefixes of the snap store API, the only
// origin-form traffic the Snap handler is given: snapd sends all of its
// store traffic to the one URL it is pointed at, so besides "/v2/..." (of
// which the registry's shapes are claimed earlier) that includes the
// "/api/v1/..." (sections, names, device sessions, download redirects)
// and "/v1/..." (device serial) endpoints.
var snapBasePaths = []string{"/v2", "/api/v1", "/v1"}

// isSnapPath reports whether path is under one of snapBasePaths.
func isSnapPath(path string) bool {
	for _, base := range snapBasePaths {
		if isUnderBasePath(path, base) {
			return true
		}
	}

	return false
}

// isUnderBasePath reports whether path is basePath itself or a
// descendant of it (basePath followed by "/").
func isUnderBasePath(path, basePath string) bool {
	return path == basePath || strings.HasPrefix(path, basePath+"/")
}
