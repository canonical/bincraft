// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package gomodproxy implements pkgproxy's Go module proxy side: a
// caching origin that speaks the GOPROXY protocol (https://go.dev/ref/
// mod#goproxy-protocol), so go clients can point GOPROXY at pkgproxy and
// share one persistent module cache instead of every machine — e.g.
// every fresh-disk CI image — re-downloading modules from the internet.
// See docs/design/gomod.md §16.
//
// It's a reverse-origin handler, like internal/snapproxy, not a variant
// of internal/proxy's forward proxy: the go client addresses the proxy
// URL as an origin (plain origin-form GETs), and on a cache miss this
// handler chains to an upstream module proxy (by default
// proxy.golang.org) rather than to version control.
//
// The protocol makes versioned content immutable: .mod and .zip
// responses for a module@version must be byte-identical for all time,
// pinned by clients via go.sum and the checksum database. So .mod/.zip
// are fetched once, hash-verified (and, by default, verified against the
// checksum database), and cached forever; list/@latest/.info — which
// change as new versions get published — are cached with a short TTL
// (RevalidateTTL) instead.
package gomodproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"gitlab.com/zygoon/go-i18n"
	"golang.org/x/mod/sumdb"
	"golang.org/x/mod/sumdb/dirhash"

	"gitlab.com/zygoon/pkgproxy/internal/flight"
	"gitlab.com/zygoon/pkgproxy/internal/gomod"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/httprange"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/revalidate"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// DefaultRevalidateTTL is how long list/@latest/.info entries are served
// before being re-fetched from upstream, mirroring
// proxy.DefaultRevalidateTTL's role for apt's dists/** and
// snapproxy.DefaultRevalidateTTL's for snap info/assertion entries.
const DefaultRevalidateTTL = 5 * time.Minute

// Log messages shared across the fetch and serve paths.
const (
	// sumdbMismatchMsg is logged when a fetched .mod/.zip's computed
	// hash disagrees with the checksum database's record for it — the
	// content is refused for the cache and a 502 goes to the client.
	sumdbMismatchMsg = "not caching a module that does not match the checksum database"
	// cannotLookUpSumdbMsg is logged when the checksum database lookup
	// itself fails (unreachable, or the version not recorded yet) — a
	// gap: the content is cached unverified, the client's own go.sum/
	// sumdb check remains the backstop.
	cannotLookUpSumdbMsg = "cannot reach the checksum database, caching the module unchecked"
	// sumdbLineMissingMsg is logged when the checksum database answered
	// but recorded no line for the fetched object kind — the same gap
	// as a failed lookup.
	sumdbLineMissingMsg = "the checksum database does not list this module, caching it unchecked"
	// sumdbSecurityMsg is logged when the checksum database's own
	// integrity checks failed — the content is refused for the cache,
	// since an unauthenticated record can't authenticate the fetch.
	sumdbSecurityMsg = "the checksum database reported a security error, not caching"
	// sumdbUnverifiableNoteMsg and sumdbUnverifiableTreeMsg are the fixed
	// prefixes golang.org/x/mod/sumdb.Client's mergeLatestMem wraps
	// around a note.Open failure (a response signed by a key we don't
	// trust, or with no verifiable signature at all) and around a
	// malformed tree body, respectively. The library formats both with
	// %v rather than %w, so the underlying note/tlog error type never
	// survives to reach us — matching these prefixes in the returned
	// error's message is the only way to tell "this response can't be
	// authenticated at all" apart from an ordinary transport/lookup
	// failure. See isUnverifiableSumdbNote.
	sumdbUnverifiableNoteMsg = "reading tree note:"
	sumdbUnverifiableTreeMsg = "reading tree:"
)

// errSumdbMismatch reports a fetched .mod/.zip whose computed hash
// disagrees with the checksum database's record for it. Such content is
// never cached and never served: the client's own go.sum/sumdb check
// would reject it anyway, so there's no best-effort answer to give it.
var errSumdbMismatch = l10n.D.Errorf("the module does not match the checksum database")

// errUpstreamStatus carries a non-200 upstream status code up the fetch
// path so the handler can reproduce it to the client. 404 and 410 in
// particular must reach the client unmodified: with a comma-separated
// GOPROXY list, the go command falls back to the next source only on
// those two codes.
type errUpstreamStatus struct {
	code int
	url  string
}

func (e errUpstreamStatus) Error() string {
	return fmt.Sprintf("gomodproxy: upstream returned status %d for %s", e.code, e.url)
}

// Handler is the go module proxy's http.Handler. Unlike proxy.Handler,
// it expects normal relative-path requests under a fixed base path
// (BasePath) against a fixed upstream module proxy (Upstream) — the go
// client is pointed at it via GOPROXY, not tunneled through it.
type Handler struct {
	Store store.Store
	// Upstream is the base URL of the upstream module proxy this
	// handler chains to on a cache miss, e.g. https://proxy.golang.org.
	Upstream *url.URL
	// BasePath is the path prefix this handler serves under (the
	// protocol's $base), stripped from r.URL.Path before parsing. It
	// must start with "/" and have no trailing slash.
	BasePath string
	// RevalidateTTL is how long list/@latest/.info entries are served
	// before being re-fetched from upstream. Zero means
	// DefaultRevalidateTTL.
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
	// Sumdb is the checksum database client used to verify fetched
	// .mod/.zip content before it's admitted to the cache. Nil skips
	// verification (the computed hash is still recorded in the cache
	// entry's metadata).
	Sumdb *sumdb.Client
	// Transport is used for upstream fetches and, when Sumdb is set,
	// inherited by the checksum database client's transport. Nil means
	// http.DefaultTransport.
	Transport http.RoundTripper
	// Now returns the current time; overridable for tests. Nil means
	// time.Now.
	Now func() time.Time
	// Logger receives diagnostic events. Nil means slog.Default().
	Logger *slog.Logger
	// Stats records cache hit/fetch counters for internal/statsapi. Nil
	// means don't record — see proxy.Handler.Stats's doc comment for
	// why this is an optional field rather than a required constructor
	// argument.
	Stats *stats.Recorder

	// group dedupes concurrent cache misses for the same immutable key
	// onto one upstream fetch.
	group flight.Group[struct{}]

	// revalidations are the list/@latest/.info revalidations in
	// progress (see serveTTL).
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

func (h *Handler) httpClient() *http.Client {
	return &http.Client{Transport: h.transport()}
}

func (h *Handler) transport() http.RoundTripper {
	if h.Transport != nil {
		return h.Transport
	}

	return http.DefaultTransport
}

// ServeHTTP dispatches one protocol request. Only GET (and HEAD, for
// curl-based debugging) are meaningful — the protocol defines no other
// methods — so anything else is a 405.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set(httpheader.Allow, httpheader.AllowGetHead)
		http.Error(w, logmsg.MethodNotAllowed, http.StatusMethodNotAllowed)

		return
	}

	req, err := gomod.Parse(strings.TrimPrefix(r.URL.Path, h.BasePath))
	if err != nil {
		http.NotFound(w, r)

		return
	}

	if req.Endpoint.Immutable() {
		h.serveImmutable(w, r, req)

		return
	}

	h.serveTTL(w, r, req)
}

// serveImmutable serves a .mod or .zip request: from the cache on a hit
// (immutable entries are never revalidated — the protocol guarantees the
// bytes never change), otherwise a singleflight-deduplicated fetch from
// upstream that is hash-verified and, by default, checked against the
// checksum database before being committed to the Store.
func (h *Handler) serveImmutable(w http.ResponseWriter, r *http.Request, req gomod.Request) {
	ctx := r.Context()

	if meta, err := h.Store.Stat(ctx, req.Key); err == nil {
		reqlog.SetOutcome(r, reqlog.OutcomeHit)
		h.Stats.RecordGoServe(req.Key, meta.Size, httprange.ObjectBodyLength(r, meta), true)
		h.serveFromStore(w, r, req, meta)

		return
	} else if !errors.Is(err, store.ErrNotFound) {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	_, err, joined := h.group.Do(req.Key, func() (struct{}, error) {
		// Shared, so detached from the request that started it
		// (gitlab.com/zygoon/pkgproxy#32).
		return struct{}{}, h.fetchAndStoreImmutable(context.WithoutCancel(ctx), req)
	})
	if err != nil {
		var upstreamErr errUpstreamStatus

		switch {
		case errors.As(err, &upstreamErr):
			// Reproduce the upstream's own status: 404/410 must reach
			// the client so it can fall back to the next GOPROXY
			// source.
			h.serveUpstreamStatus(w, upstreamErr.code)
		case errors.Is(err, errSumdbMismatch):
			h.logger().Error(i18n.MarkForTranslation(sumdbMismatchMsg), logkey.Key, req.Key, logkey.Error, err)
			http.Error(w, logmsg.CannotFetchFromUpstream, http.StatusBadGateway)
		default:
			h.logger().Error(i18n.MarkForTranslation(logmsg.CannotFetchFromUpstream), logkey.Key, req.Key, logkey.Error, err)
			http.Error(w, logmsg.CannotFetchFromUpstream, http.StatusBadGateway)
		}

		return
	}

	meta, err := h.Store.Stat(ctx, req.Key)
	if err != nil {
		http.Error(w, logmsg.CacheEntryMissingAfterFetch, http.StatusInternalServerError)

		return
	}

	// joined means this caller rode someone else's in-flight fetch —
	// it never contacted the origin itself, so it counts as a hit, the
	// same reasoning as proxy.serveCached.
	if joined {
		reqlog.SetOutcome(r, reqlog.OutcomeJoined)
	} else {
		reqlog.SetOutcome(r, reqlog.OutcomeFetched)
	}

	h.Stats.RecordGoServe(req.Key, meta.Size, httprange.ObjectBodyLength(r, meta), joined)
	h.serveFromStore(w, r, req, meta)
}

// serveTTL serves one of the protocol's mutable endpoints (list,
// @latest, .info): from the cache while fresh, otherwise re-fetched from
// upstream, and served stale if the upstream fails — a CI build shouldn't
// die because the upstream was flaky. See revalidate.ServeDoc.
func (h *Handler) serveTTL(w http.ResponseWriter, r *http.Request, req gomod.Request) {
	revalidate.ServeDoc(w, r, &h.revalidations, revalidate.Doc{
		Store:       h.Store,
		Key:         req.Key,
		URL:         h.upstreamURL(req),
		Client:      h.httpClient(),
		ContentType: req.Endpoint.ContentType(),
		TTL:         h.ttl(),
		Policy:      h.revalidatePolicy(),
		Logger:      h.logger(),
		Record: func(size, sent int64, hit bool) {
			h.Stats.RecordGoServe(req.Key, size, sent, hit)
		},
		Meta: func(data []byte) store.ObjectMeta {
			sum := sha256.Sum256(data)
			return store.ObjectMeta{ContentHash: "sha256:" + hex.EncodeToString(sum[:])}
		},
	})
}

// fetchAndStoreImmutable fetches one immutable endpoint's content from
// upstream, computes its content hash, verifies it against the checksum
// database when one is configured, and commits it to the Store only on
// success — so a half-fetched or mismatching object never appears as a
// cache hit (the Store's write-then-commit contract doing the work).
//
// The body is streamed once, fanned out to the store writer and (for
// .zip) a temp file: dirhash.HashZip reads from a file path rather than
// a reader, and validates the module zip's layout as a side effect.
// .mod files are buffered in memory instead (small, no layout to
// validate) and hashed via dirhash.Hash1 over a single file literally
// named "go.mod" — matching cmd/go/internal/modfetch's own goModSum, not
// a plain sha256 of the raw bytes (see the EndpointMod branch below).
func (h *Handler) fetchAndStoreImmutable(ctx context.Context, req gomod.Request) error {
	body, code, err := h.fetchUpstream(ctx, req)
	if err != nil {
		return err
	}

	if code != http.StatusOK {
		_, _ = io.Copy(io.Discard, body)
		_ = body.Close()

		return errUpstreamStatus{code: code, url: h.upstreamURL(req)}
	}

	writer, err := h.Store.Create(ctx, req.Key)
	if err != nil {
		_ = body.Close()

		return err
	}

	defer func() { _ = writer.Discard() }()

	var (
		tmp    *os.File
		modBuf bytes.Buffer // used only for EndpointMod
	)

	var writers []io.Writer
	writers = append(writers, writer)

	if req.Endpoint == gomod.EndpointZip {
		tmp, err = os.CreateTemp("", "gomodproxy-*.zip")
		if err != nil {
			_ = body.Close()

			return err
		}

		defer func() { _ = os.Remove(tmp.Name()) }()

		writers = append(writers, tmp)
	} else {
		writers = append(writers, &modBuf)
	}

	n, err := io.Copy(io.MultiWriter(writers...), body)
	_ = body.Close()

	if err != nil {
		return err
	}

	var contentHash string

	if req.Endpoint == gomod.EndpointZip {
		if err := tmp.Close(); err != nil {
			return err
		}

		contentHash, err = dirhash.HashZip(tmp.Name(), dirhash.DefaultHash)
		if err != nil {
			return err
		}
	} else { // EndpointMod
		// Matches cmd/go/internal/modfetch's own goModSum: the h1: hash
		// of a go.mod file is dirhash.Hash1 over a single file literally
		// named "go.mod" — not a plain sha256 of the raw bytes. Getting
		// this wrong makes every fetched go.mod fail checksum database
		// verification (caught by internal/integration's real podman/go
		// interop test, not by this package's own unit tests, which
		// stub the sumdb client's expected hash rather than deriving it
		// independently).
		contentHash, err = dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(modBuf.Bytes())), nil
		})
		if err != nil {
			return err
		}
	}

	if err := h.verifyAgainstSumdb(ctx, req, contentHash); err != nil {
		return err
	}

	return writer.Commit(ctx, store.ObjectMeta{
		Size:        n,
		StoredAt:    h.now(),
		ContentHash: contentHash,
		Immutable:   true,
	})
}

// verifyAgainstSumdb checks a freshly fetched .mod/.zip's content hash
// against the checksum database's record for req, if h.Sumdb is set.
//
// It returns an error — and the caller refuses to cache — only when the
// database is reachable and disagrees with the fetch: either it recorded
// a different hash (errSumdbMismatch) or its own integrity checks
// failed, in which case the record can't authenticate the fetch at all.
// Every other outcome returns nil and the content is cached: a failed
// lookup (database unreachable, version not recorded yet) or a missing
// line is logged as a gap and cached anyway — the same stance as apt's
// InRelease trust root, whose hash nothing lists. The client's own
// go.sum/sumdb verification remains the backstop either way.
// sumdbGoModSuffix requests (and, in a returned go.sum line, marks) the
// go.mod-only hash rather than the module zip's hash — see
// golang.org/x/mod/sumdb.Client.Lookup's doc comment.
const sumdbGoModSuffix = "/go.mod"

func (h *Handler) verifyAgainstSumdb(ctx context.Context, req gomod.Request, contentHash string) error {
	if h.Sumdb == nil {
		return nil
	}

	// sumdb.Client.Lookup returns exactly the go.sum lines whose version
	// matches the vers argument verbatim — for a .mod fetch that means
	// passing the "/go.mod" suffix, or the record it returns holds only
	// the module's zip-hash line and never the go.mod-hash line we
	// actually need to check below.
	lookupVersion := req.Version
	if req.Endpoint == gomod.EndpointMod {
		lookupVersion += sumdbGoModSuffix
	}

	lines, err := h.Sumdb.Lookup(req.Module, lookupVersion)
	if err != nil {
		if errors.Is(err, sumdb.ErrSecurity) || isUnverifiableSumdbNote(err) {
			h.logger().Error(i18n.MarkForTranslation(sumdbSecurityMsg), logkey.Key, req.Key, logkey.Error, err)

			return l10n.D.Errorf("%w: %v", errSumdbMismatch, err)
		}

		h.logger().Warn(i18n.MarkForTranslation(cannotLookUpSumdbMsg), logkey.Key, req.Key, logkey.Error, err)

		return nil
	}

	prefix := req.Module + " " + req.Version
	if req.Endpoint == gomod.EndpointMod {
		prefix += sumdbGoModSuffix
	}

	prefix += " "

	for _, line := range lines {
		if !strings.HasPrefix(line, prefix) {
			continue
		}

		// expected keeps its "h1:" prefix here (unlike prefix itself)
		// so it compares equal to contentHash, which is always built
		// with that prefix too (see the EndpointZip/EndpointMod
		// branches above).
		expected := strings.TrimPrefix(line, prefix)
		if expected != contentHash {
			return l10n.D.Errorf("%w: %s: expected %s, got %s", errSumdbMismatch, req.Key, expected, contentHash)
		}

		return nil
	}

	h.logger().Warn(i18n.MarkForTranslation(sumdbLineMissingMsg), logkey.Key, req.Key)

	return nil
}

// isUnverifiableSumdbNote reports whether err is golang.org/x/mod/sumdb's
// note.Open or tlog.ParseTree failure — the response's signature doesn't
// verify under our trusted key (wrong or unknown signer), or its tree
// body is malformed. This is functionally a security failure too: the
// response can't be authenticated at all, same as errors.Is(err,
// sumdb.ErrSecurity) — but the library doesn't wrap it in ErrSecurity
// (that sentinel is reserved for a *provable* Merkle-tree inconsistency),
// so a plain errors.Is check misses it. See sumdbUnverifiableNoteMsg.
func isUnverifiableSumdbNote(err error) bool {
	msg := err.Error()

	return strings.Contains(msg, sumdbUnverifiableNoteMsg) || strings.Contains(msg, sumdbUnverifiableTreeMsg)
}

// fetchUpstream GETs req's key from the upstream module proxy, returning
// the (open) response body and its status code; on a transport error the
// body is nil. The caller always closes the body when it's non-nil.
func (h *Handler) fetchUpstream(ctx context.Context, req gomod.Request) (io.ReadCloser, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, h.upstreamURL(req), nil)
	if err != nil {
		return nil, 0, err
	}

	resp, err := h.httpClient().Do(request)
	if err != nil {
		return nil, 0, err
	}

	return resp.Body, resp.StatusCode, nil
}

// upstreamURL builds the upstream proxy's URL for req: the upstream base
// (which may itself carry a path, e.g. a /cached-only-style variant)
// joined with req's key — the protocol's URL space, which is exactly
// what a proxy upstream expects to be addressed with.
func (h *Handler) upstreamURL(req gomod.Request) string {
	return strings.TrimSuffix(h.Upstream.String(), "/") + "/" + req.Key
}

// serveFromStore answers r from the committed cache entry for req.
func (h *Handler) serveFromStore(w http.ResponseWriter, r *http.Request, req gomod.Request, meta store.ObjectMeta) {
	httprange.ServeObject(w, r, h.Store, req.Key, meta, req.Endpoint.ContentType())
}

// serveUpstreamStatus reproduces an upstream non-200 status to the
// client, unmodified — see errUpstreamStatus for why 404/410 in
// particular must survive the trip.
func (h *Handler) serveUpstreamStatus(w http.ResponseWriter, code int) {
	http.Error(w, http.StatusText(code), code)
}
