// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package lxdproxy caches LXD's read-only simplestreams image-server
// protocol: `lxc remote add <name> <url> --protocol=simplestreams` can
// point at pkgproxy directly, at "<base>/<name>", instead of the real
// mirror. Full server-to-server "lxd"-protocol remotes (mTLS, a stateful
// management API) are out of scope — see docs/design/lxd.md §17.1.
//
// Like internal/gomodproxy and unlike internal/snapproxy, no response
// body ever needs rewriting: every path a simplestreams document points
// to next is already relative to the mirror root, so a transparent,
// path-preserving relay under this handler's own base path keeps
// everything self-consistent automatically. What *is* shared with
// internal/proxy's apt side is the caching policy shape: streams/v1/
// index.json and per-content-id product catalogs are small, mutable
// metadata (short-TTL revalidated pass-through, parsed as a side effect
// to learn blob path -> SHA256 mappings — see internal/lxdindex), while
// the blob files those catalogs describe (root filesystem images,
// metadata tarballs, VM disk images) are immutable and individually
// SHA256-addressed: fetched once, hash-verified, and cached forever.
//
// Per docs/design/lxd.md §17.3, a blob is only ever fetched/cached if its
// path was already learned from a parsed product catalog — a strict
// allowlist, not apt's more permissive "cache anyway with a logged gap"
// stance — so a path this proxy has never seen listed anywhere is
// refused (404), never fetched blind.
package lxdproxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/fill"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/httprange"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/lxdindex"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/relpath"
	"gitlab.com/zygoon/pkgproxy/internal/revalidate"
	"gitlab.com/zygoon/pkgproxy/internal/simplestreams"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// DefaultRevalidateTTL is how long a cached index/product-catalog entry
// is served before being re-fetched from the remote, mirroring
// gomodproxy.DefaultRevalidateTTL's role for the GOPROXY protocol's
// mutable endpoints.
const DefaultRevalidateTTL = 5 * time.Minute

// jsonSuffix is every metadata document's file extension — used both to
// classify a request path (ServeHTTP) and to infer a cached object's
// Content-Type from its key (contentTypeForKey).
const jsonSuffix = ".json"

// Log messages used across the metadata and blob fetch paths.
const (
	cannotParseIndexMsg    = "cannot parse an LXD image index; caching it unchanged"
	cannotParseProductMsg  = "cannot parse an LXD image catalog; caching it unchanged"
	productHashMismatchMsg = "an LXD image catalog does not match the hash its index gives"
	cannotFetchBlobMsg     = "cannot fetch an LXD image file"
	hashMismatchMsg        = "not caching an LXD image file that does not match its hash"
)

// Handler is the LXD simplestreams reverse-relay's http.Handler.
type Handler struct {
	Store store.Store
	// Remotes maps a configured remote name (the first path segment
	// after BasePath, e.g. "images") to that remote's real upstream
	// mirror root. A request naming any other first segment is refused
	// with 404 — this map is the whole of what this handler is willing
	// to serve.
	Remotes map[string]*url.URL
	// BasePath is the path prefix this handler serves under, stripped
	// from r.URL.Path before parsing. It must start with "/" and have no
	// trailing slash.
	BasePath string
	// RevalidateTTL is how long a cached index/product-catalog entry is
	// served before being re-fetched. Zero means DefaultRevalidateTTL.
	RevalidateTTL time.Duration

	// Offline, when on, freezes RevalidateTTL (see offline.Switch.TTL):
	// no entry is ever revalidated. The upstream itself is refused by the
	// Transport (or Dial) the caller built from the same Switch. Nil means
	// always online.
	Offline *offline.Switch
	// RevalidateWait and UpstreamRetryInterval bound what revalidating a
	// stale entry may cost a request; see internal/revalidate. Zero means
	// its defaults.
	RevalidateWait        time.Duration
	UpstreamRetryInterval time.Duration
	// Lookup tracks the expected SHA256 of every blob path learned from
	// a parsed product catalog, and the expected SHA256 of every product
	// catalog path learned from a parsed stream index. Must be set.
	Lookup lxdindex.Lookup
	// Transport is used for upstream fetches. Nil means
	// http.DefaultTransport.
	Transport http.RoundTripper
	// Now returns the current time; overridable for tests. Nil means
	// time.Now.
	Now func() time.Time
	// Logger receives diagnostic events. Nil means slog.Default().
	Logger *slog.Logger
	// Stats records cache hit/fetch counters for internal/statsapi. Nil
	// means don't record.
	Stats *stats.Recorder

	// fills are the blob downloads in progress (see serveBlob).
	fills fill.Group

	// revalidations are the index/product-catalog revalidations in
	// progress (see serveMetadataTTL).
	revalidations revalidate.Group[revalidate.Fetched]
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}

	return time.Now()
}

func (h *Handler) revalidatePolicy() revalidate.Policy {
	return revalidate.Policy{Wait: h.RevalidateWait, RetryInterval: h.UpstreamRetryInterval, Now: h.now, Epoch: h.Offline.Epoch}
}

func (h *Handler) ttl() time.Duration {
	if h.RevalidateTTL > 0 {
		return h.Offline.TTL(h.RevalidateTTL)
	}

	return h.Offline.TTL(DefaultRevalidateTTL)
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}

	return slog.Default()
}

func (h *Handler) transport() http.RoundTripper {
	if h.Transport != nil {
		return h.Transport
	}

	return http.DefaultTransport
}

func (h *Handler) httpClient() *http.Client {
	return &http.Client{Transport: h.transport()}
}

// ServeHTTP dispatches one simplestreams request. Only GET (and HEAD, for
// curl-based debugging) are meaningful — the protocol defines no other
// methods — so anything else is a 405.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set(httpheader.Allow, httpheader.AllowGetHead)
		http.Error(w, logmsg.MethodNotAllowed, http.StatusMethodNotAllowed)

		return
	}

	remote, rest, ok := splitRemoteAndPath(h.BasePath, r.URL.Path)
	if !ok {
		http.NotFound(w, r)

		return
	}

	upstream, ok := h.Remotes[remote]
	if !ok {
		http.NotFound(w, r)

		return
	}

	reqPath, ok := cleanRelPath(rest)
	if !ok {
		http.Error(w, "invalid path", http.StatusBadRequest)

		return
	}

	switch {
	case reqPath == simplestreams.IndexPath:
		h.serveIndex(w, r, remote, upstream, reqPath)
	case strings.HasSuffix(reqPath, jsonSuffix):
		h.serveProduct(w, r, remote, upstream, reqPath)
	default:
		h.serveBlob(w, r, remote, upstream, reqPath)
	}
}

// splitRemoteAndPath strips basePath from urlPath and splits the
// remainder into a remote name (the first path segment) and the rest.
// ok is false if urlPath isn't under basePath, or names no remote at all
// (a request for basePath itself, e.g. "/lxd" or "/lxd/") or no path
// within the remote (e.g. "/lxd/images" or "/lxd/images/").
func splitRemoteAndPath(basePath, urlPath string) (remote, rest string, ok bool) {
	trimmed, found := strings.CutPrefix(urlPath, basePath)
	if !found {
		return "", "", false
	}

	trimmed = strings.TrimPrefix(trimmed, "/")
	if trimmed == "" {
		return "", "", false
	}

	remote, rest, found = strings.Cut(trimmed, "/")
	if !found || remote == "" || rest == "" {
		return "", "", false
	}

	return remote, rest, true
}

// cleanRelPath validates and normalizes rest (the client-supplied path
// remainder within a remote, after the remote name has already been
// stripped and validated against the trusted Remotes config): rejects
// anything that normalizes to a parent-directory escape or an absolute
// path, via the same relpath.Clean check internal/store/fslocal's own
// key validation uses — this is the actual security boundary against a
// malicious client, remote names being config-controlled only (see
// docs/design/lxd.md §17.3).
func cleanRelPath(rest string) (string, bool) {
	return relpath.Clean(rest)
}

// serveIndex serves the top-level streams/v1/index.json for remote: a
// mutable, TTL-revalidated fetch that, on success, is parsed to learn
// which product-catalog paths exist and (when the remote publishes them)
// their expected SHA256.
func (h *Handler) serveIndex(w http.ResponseWriter, r *http.Request, remote string, upstream *url.URL, reqPath string) {
	key := remote + "/" + reqPath

	h.serveMetadataTTL(w, r, key, upstream, reqPath, func(body []byte) {
		si, err := simplestreams.ParseStreamIndex(bytes.NewReader(body))
		if err != nil {
			h.logger().Warn(i18n.MarkForTranslation(cannotParseIndexMsg), logkey.Key, key, logkey.Error, err)

			return
		}

		h.Lookup.UpdateIndex(remote, si)
	})
}

// serveProduct serves a candidate product-catalog document (any path
// ending in ".json" other than the top-level index) for remote: a
// mutable, TTL-revalidated fetch that, on success, is parsed to learn
// blob paths and their expected SHA256 — the step that admits a blob
// path into the strict allowlist serveBlob enforces. A parse failure just
// caches and serves the raw bytes unmodified, logged: a document this
// handler doesn't recognize the shape of is still a valid response to
// relay, it just teaches nothing new to Lookup.
func (h *Handler) serveProduct(w http.ResponseWriter, r *http.Request, remote string, upstream *url.URL, reqPath string) {
	key := remote + "/" + reqPath

	h.serveMetadataTTL(w, r, key, upstream, reqPath, func(body []byte) {
		pc, err := simplestreams.ParseProductCatalog(bytes.NewReader(body))
		if err != nil {
			h.logger().Warn(i18n.MarkForTranslation(cannotParseProductMsg), logkey.Key, key, logkey.Error, err)

			return
		}

		h.Lookup.UpdateProduct(remote, simplestreams.Files(pc))

		// Opportunistic secondary check, never load-bearing (nothing
		// verifies index.json itself) — see
		// simplestreams.StreamIndex.ExpectedSHA256's doc comment.
		if expected, ok := h.Lookup.ExpectedIndexSHA256(remote, reqPath); ok {
			sum := sha256.Sum256(body)
			if !strings.EqualFold(hex.EncodeToString(sum[:]), expected) {
				h.logger().Warn(i18n.MarkForTranslation(productHashMismatchMsg), logkey.Key, key, logkey.Expected, expected)
			}
		}
	})
}

// serveMetadataTTL serves one mutable metadata endpoint (index.json or a
// product catalog) identified by key/reqPath: from the cache while
// fresh, otherwise re-fetched from upstream. onFetched runs once, as a
// side effect, on a successful (200) fetch, before the body is cached —
// it's where serveIndex/serveProduct do their protocol-specific parsing.
// If the re-fetch fails but a stale entry exists, the stale entry is
// served with a warning rather than failing the request — the same
// stance gomodproxy.serveTTL takes for the GOPROXY protocol's mutable
// endpoints.
func (h *Handler) serveMetadataTTL(w http.ResponseWriter, r *http.Request, key string, upstream *url.URL, reqPath string, onFetched func(body []byte)) {
	revalidate.ServeDoc(w, r, &h.revalidations, revalidate.Doc{
		Store:       h.Store,
		Key:         key,
		URL:         upstreamURL(upstream, reqPath),
		Client:      h.httpClient(),
		ContentType: contentTypeForKey(key),
		TTL:         h.ttl(),
		Policy:      h.revalidatePolicy(),
		Logger:      h.logger(),
		Record: func(size, sent int64, hit bool) {
			h.Stats.RecordLxdServe(key, size, sent, hit)
		},
		Fetched: onFetched,
	})
}

// upstreamURL joins upstream's mirror root with reqPath — simplestreams'
// URL space is entirely self-relative (see the package doc), so this
// join is all that's ever needed to reach any file a document points to.
func upstreamURL(upstream *url.URL, reqPath string) string {
	return strings.TrimSuffix(upstream.String(), "/") + "/" + reqPath
}

// serveFromStore answers r from the committed cache entry at key.
func (h *Handler) serveFromStore(w http.ResponseWriter, r *http.Request, key string, meta store.ObjectMeta) {
	httprange.ServeObject(w, r, h.Store, key, meta, contentTypeForKey(key))
}

// contentTypeForKey infers a stored object's Content-Type from its key's
// shape — every metadata document this handler ever caches ends in
// ".json" (see ServeHTTP's classification), everything else is a blob.
func contentTypeForKey(key string) string {
	if strings.HasSuffix(key, jsonSuffix) {
		return httpheader.JSON
	}

	return httpheader.OctetStream
}
