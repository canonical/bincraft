// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package proxy wires together cache-key resolution, the blob store, the
// origin fetcher, and the index lookup into the forward-proxy HTTP
// handler. See docs/design/apt.md §7.5 and §8.
package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/apt"
	"gitlab.com/zygoon/pkgproxy/internal/cachekey"
	"gitlab.com/zygoon/pkgproxy/internal/fill"
	"gitlab.com/zygoon/pkgproxy/internal/flight"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/httprange"
	"gitlab.com/zygoon/pkgproxy/internal/index"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/origin"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/revalidate"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// DefaultRevalidateTTL is how long a PolicyRevalidate entry is served
// without contacting the origin, absorbing a burst of near-simultaneous
// requests (e.g. a fleet all running apt update) into one origin hit. See
// docs/design/apt.md §4.3.
const DefaultRevalidateTTL = 5 * time.Minute

// DefaultMinForcedRevalidateInterval is how recently an entry must have
// been checked against the origin for a client's Cache-Control: no-cache
// (or a max-age it exceeds) to be answered from the cache anyway. It keeps
// one client — or a retry loop — from turning every request into an origin
// round trip; see Handler.MinForcedRevalidateInterval.
const DefaultMinForcedRevalidateInterval = 30 * time.Second

// distsPrefix is the archive-relative path prefix for apt's dists/**
// metadata tree.
const distsPrefix = "dists/"

var (
	errOriginNotFound = l10n.D.Errorf("the mirror answered 404")
	errHashMismatch   = l10n.D.Errorf("the download does not match its expected hash")
)

// Handler is the proxy's http.Handler. It implements standard
// forward-proxy semantics: it expects an absolute-URI request line
// (r.URL.Scheme and r.URL.Host populated), not a relative path against a
// fixed upstream — see docs/design/apt.md §7.5. CONNECT requests (apt's
// https:// sources routed through Acquire::http::Proxy) get a blind,
// uncached tunnel to port 443 only — see handleConnect and docs/design.md
// §1, docs/design/apt.md §3.
//
// Implementation note relative to docs/design/apt.md §8 step 6: pool/** blobs
// are filled by a fetch detached from any client and served by tailing the
// bytes as they are written (stream.go), so a slow origin never leaves a
// client waiting in silence. Everything else — dists/** metadata, which is
// small, parsed and revalidated — is written to the Store first and then
// served from it, including singleflight waiters, who read the leader's
// committed result the same way a later cache hit would.
type Handler struct {
	Resolver cachekey.Resolver
	Store    store.Store
	Origin   origin.Fetcher
	Index    index.Lookup

	// RevalidateTTL is how long a PolicyRevalidate entry is served
	// without revalidation. Zero means DefaultRevalidateTTL.
	RevalidateTTL time.Duration

	// Offline, when on, freezes RevalidateTTL (see offline.Switch.TTL):
	// no entry is ever revalidated. The upstream itself is refused by the
	// Transport (or Dial) the caller built from the same Switch. Nil means
	// always online.
	Offline *offline.Switch
	// MinForcedRevalidateInterval bounds how often client Cache-Control
	// (no-cache, max-age) can force an origin revalidation of a
	// PolicyRevalidate entry before RevalidateTTL has expired: an entry
	// checked against the origin more recently than this is served from
	// the cache regardless. Zero means DefaultMinForcedRevalidateInterval.
	MinForcedRevalidateInterval time.Duration
	// FillDrainTimeout bounds how long a pool/** download whose content
	// failed hash verification waits for the clients still receiving it
	// before discarding it (see stream.go). Zero means
	// DefaultFillDrainTimeout.
	FillDrainTimeout time.Duration
	// RevalidateWait bounds how long a request waits for the
	// revalidation of a dists/** entry that it could answer from the
	// cache: past it the cached entry is served, and the revalidation
	// carries on in the background. Zero means DefaultRevalidateWait.
	RevalidateWait time.Duration
	// OriginRetryInterval is how long, after an origin failed (was
	// unreachable, stalled, answered 5xx, or ran past RevalidateWait),
	// the dists/** entries it serves are answered from the cache
	// without trying it again. Zero means DefaultOriginRetryInterval.
	OriginRetryInterval time.Duration
	// Now returns the current time; overridable for tests. Nil means
	// time.Now.
	Now func() time.Time
	// Logger receives diagnostic events (hash mismatches, index-parse
	// failures, "gap" caching without a known hash). Nil means
	// slog.Default().
	Logger *slog.Logger

	// Dial opens the origin connection for a CONNECT tunnel (see
	// handleConnect). Nil means (&net.Dialer{}).DialContext. Overridable
	// so tests can redirect a "CONNECT host:443" without binding an
	// actual port 443.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)

	// Stats records cache hit/fetch counters for internal/statsapi. Nil
	// means don't record (stats.Recorder's methods are nil-safe no-ops
	// too, but this field being optional avoids every caller needing a
	// stats.Recorder just to construct a Handler, e.g. in tests).
	Stats *stats.Recorder

	// group dedupes concurrent cache fetches of a key; fallbacks, the
	// origin fetches of passthroughFallback.
	group     flight.Group[struct{}]
	fallbacks flight.Group[*bufferedResponse]

	// fills are the pool/** downloads in progress; see stream.go.
	fills fill.Group

	// revalidations are the dists/** revalidations in progress, and the
	// origin hosts that failed recently; see stale.go.
	revalidations revalidate.Group[struct{}]
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}

	return time.Now()
}

func (h *Handler) ttl() time.Duration {
	if h.RevalidateTTL > 0 {
		return h.Offline.TTL(h.RevalidateTTL)
	}

	return h.Offline.TTL(DefaultRevalidateTTL)
}

func (h *Handler) minForcedInterval() time.Duration {
	if h.MinForcedRevalidateInterval > 0 {
		return h.MinForcedRevalidateInterval
	}

	return DefaultMinForcedRevalidateInterval
}

func (h *Handler) fillDrainTimeout() time.Duration {
	if h.FillDrainTimeout > 0 {
		return h.FillDrainTimeout
	}

	return DefaultFillDrainTimeout
}

// clientForcesRevalidation reports whether r's Cache-Control asks for fresher
// content than an entry of the given age (time since it was last checked
// against the origin) — and the entry has not been checked within
// MinForcedRevalidateInterval, which bounds the origin traffic a client can
// cause this way. The resulting revalidation is a conditional GET, so it
// costs the origin a 304 and the client nothing extra unless the content
// really changed.
func (h *Handler) clientForcesRevalidation(r *http.Request, age time.Duration) bool {
	if h.Offline.On() {
		return false
	}

	maxAge, ok := clientMaxAge(r.Header)

	return ok && age > maxAge && age >= h.minForcedInterval()
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}

	return slog.Default()
}

func (h *Handler) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if h.Dial != nil {
		return h.Dial(ctx, network, addr)
	}

	return (&net.Dialer{}).DialContext(ctx, network, addr)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		h.handleConnect(w, r)
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not supported", http.StatusMethodNotAllowed)
		return
	}

	if r.URL.Scheme != "http" || r.URL.Host == "" {
		http.Error(w, "expected an absolute-URI request line from a forward-proxy client (configure Acquire::http::Proxy)", http.StatusBadRequest)
		return
	}

	resolved, err := h.Resolver.Resolve(r.URL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	switch resolved.Policy {
	case cachekey.PolicyImmutable:
		h.serveCached(w, r, resolved, true)
	case cachekey.PolicyRevalidate:
		h.serveCached(w, r, resolved, false)
	default:
		h.passthrough(w, r, resolved)
	}
}

// handleConnect implements CONNECT as a blind, uncached TCP tunnel,
// restricted to port 443 — see docs/design.md §1 and docs/design/apt.md §3. apt's http/https
// method sends CONNECT to whatever Acquire::http::Proxy names for *any*
// https:// source, with no separate Acquire::https::Proxy needed to trigger
// it, so a client with a mix of http:// and https:// sources.list entries
// has no way to avoid this traffic reaching us. Restricting to port 443
// keeps this scoped to "let HTTPS apt sources through" rather than a
// general-purpose TCP relay — cachekey.PathResolver already passes plain
// http:// through to any host/port with no allowlist, so this doesn't
// meaningfully change the proxy's existing threat model.
//
// We never terminate TLS, cache, or verify tunneled content: it's opaque
// ciphertext to us, and stays that way. The origin connection is dialed
// before the client connection is hijacked, so a dial failure still gets a
// normal HTTP error response instead of a half-open hijack.
func (h *Handler) handleConnect(w http.ResponseWriter, r *http.Request) {
	_, port, err := net.SplitHostPort(r.Host)
	if err != nil || port != "443" {
		http.Error(w, "pkgproxy only tunnels CONNECT to port 443", http.StatusForbidden)
		return
	}

	upstream, err := h.dial(r.Context(), "tcp", r.Host)
	if err != nil {
		http.Error(w, "cannot connect to upstream: "+err.Error(), http.StatusBadGateway)
		return
	}

	hijacker, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()

		http.Error(w, "connect: proxy connection does not support hijacking", http.StatusInternalServerError)

		return
	}

	client, buf, err := hijacker.Hijack()
	if err != nil {
		_ = upstream.Close()

		http.Error(w, "connect: "+err.Error(), http.StatusInternalServerError)

		return
	}

	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = client.Close()
		_ = upstream.Close()

		return
	}

	reqlog.SetOutcome(r, reqlog.OutcomeTunnel)

	var wg sync.WaitGroup

	wg.Add(2)

	go func() {
		defer wg.Done()
		defer func() { _ = upstream.Close() }()
		// buf.Reader may already hold bytes the client sent right after
		// CONNECT (before we finished hijacking) — drain those to
		// upstream before relaying the raw connection.
		_, _ = io.Copy(upstream, buf)
	}()
	go func() {
		defer wg.Done()
		defer func() { _ = client.Close() }()

		_, _ = io.Copy(client, upstream)
	}()
	wg.Wait()
}

// serveCached implements the PolicyImmutable and PolicyRevalidate paths.
// immutable selects which: immutable entries are never revalidated once
// cached; revalidate entries are revalidated after RevalidateTTL.
func (h *Handler) serveCached(w http.ResponseWriter, r *http.Request, resolved cachekey.Resolved, immutable bool) {
	ctx := r.Context()
	meta, err := h.Store.Stat(ctx, resolved.Key)

	// viaFetch is false if this particular caller rode someone else's
	// in-flight fetch (it joined the flight) rather than triggering its
	// own origin request — recorded as a cache hit below, same as it is
	// for the immediate-hit case, since this request itself avoided a
	// fresh origin fetch either way. The caller that started the fetch
	// counts as a fetch, however many joined it.
	var viaFetch, revalidated bool

	switch {
	case err == nil:
		hashOK := immutable || h.contentHashStillExpected(ctx, resolved, meta)

		age := h.now().Sub(meta.StoredAt)
		fresh := immutable || (age < h.ttl() && !h.clientForcesRevalidation(r, age))

		if hashOK && fresh {
			reqlog.SetOutcome(r, reqlog.OutcomeHit)
			h.Stats.RecordAptServe(resolved.Key, meta.Size, storeBodyLength(r, meta), true)
			h.serveFromStore(w, r, resolved.Key, meta)

			return
		}

		// hashOK false means our own index (refreshed by a Release/
		// InRelease fetch that outran this object's own TTL) already
		// disagrees with what's cached. Trusting the origin's
		// Last-Modified in that case is exactly how a stale entry
		// survives indefinitely (a 304 from a mirror whose
		// Last-Modified lags its content) — so skip the conditional
		// GET and force a full unconditional fetch instead.
		cond := origin.ConditionalHeaders{IfModifiedSince: meta.LastModified}
		if !hashOK {
			cond = origin.ConditionalHeaders{}
		}

		fetch := func(ctx context.Context) (struct{}, error) {
			return struct{}{}, h.fetchStoreAndIndex(ctx, resolved, immutable, cond, nil)
		}

		var joined bool

		if hashOK {
			// With the cached copy to fall back on, the revalidation
			// may cost this request only so much: a mirror that is
			// down or misbehaving must not take apt update down with
			// it (gitlab.com/zygoon/pkgproxy#33). See
			// internal/revalidate.
			_, joined, err = h.revalidations.Do(ctx, h.revalidatePolicy(), originHost(resolved), resolved.Key, fetch)
			if err != nil && ctx.Err() != nil {
				return
			}

			if err != nil && servableStale(err) {
				h.serveStale(w, r, resolved, meta, err)
				return
			}
		} else {
			// Shared by every request for the key that arrives while
			// it runs, so it must not be cancelled with the one that
			// started it (gitlab.com/zygoon/pkgproxy#32).
			_, err, joined = h.group.Do(resolved.Key, func() (struct{}, error) {
				return fetch(context.WithoutCancel(ctx))
			})
		}

		if err != nil {
			h.handleFetchError(w, r, resolved, err)
			return
		}

		viaFetch = !joined
		revalidated = true

	case errors.Is(err, store.ErrNotFound) && streamable(resolved, immutable):
		h.serveFilled(w, r, resolved)
		return

	case errors.Is(err, store.ErrNotFound):
		var joined bool

		_, err, joined = h.group.Do(resolved.Key, func() (struct{}, error) {
			return struct{}{}, h.fetchStoreAndIndex(context.WithoutCancel(ctx), resolved, immutable, origin.ConditionalHeaders{}, nil)
		})
		if err != nil {
			h.handleFetchError(w, r, resolved, err)
			return
		}

		viaFetch = !joined

	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	meta, err = h.Store.Stat(ctx, resolved.Key)
	if err != nil {
		http.Error(w, logmsg.CacheEntryMissingAfterFetch, http.StatusInternalServerError)
		return
	}

	switch {
	case !viaFetch:
		reqlog.SetOutcome(r, reqlog.OutcomeJoined)
	case revalidated:
		reqlog.SetOutcome(r, reqlog.OutcomeRevalidated)
	default:
		reqlog.SetOutcome(r, reqlog.OutcomeFetched)
	}

	h.Stats.RecordAptServe(resolved.Key, meta.Size, storeBodyLength(r, meta), !viaFetch)
	h.serveFromStore(w, r, resolved.Key, meta)
}

// servableStale reports whether a revalidation that failed with err may
// be answered from the stale cached entry: any failure but the origin
// saying the file is gone (404 or 410, relayed as a 404) or sending
// content that failed verification (handled by passthroughFallback).
func servableStale(err error) bool {
	return !errors.Is(err, errOriginNotFound) && !errors.Is(err, errHashMismatch)
}

func (h *Handler) handleFetchError(w http.ResponseWriter, r *http.Request, resolved cachekey.Resolved, err error) {
	switch {
	case errors.Is(err, errOriginNotFound):
		http.NotFound(w, r)
	case errors.Is(err, errHashMismatch):
		// The bad content is not cached, but the client still gets a
		// best-effort answer straight from the origin, unmodified —
		// see docs/design/apt.md §8 step 7. Deduplicated (unlike plain
		// passthrough) since this is exactly the case — a broken or
		// malicious mirror — where concurrent requests shouldn't each
		// hammer origin independently. The one exception is a pool/**
		// fill, too large to buffer: serveFilled streams
		// each waiter its own passthrough instead.
		h.passthroughFallback(w, r, resolved)
	default:
		h.logger().Error(i18n.MarkForTranslation(logmsg.CannotFetchFromUpstream), logkey.Key, resolved.Key, logkey.Error, err)
		http.Error(w, logmsg.CannotFetchFromUpstream, http.StatusBadGateway)
	}
}

// fetchStoreAndIndex fetches resolved.OriginURL, verifies/stores the
// result, and (for non-immutable entries) updates the index. cond carries
// If-Modified-Since for revalidation; it is the zero value for a first-time
// fetch.
func (h *Handler) fetchStoreAndIndex(ctx context.Context, resolved cachekey.Resolved, immutable bool, cond origin.ConditionalHeaders, fl *fill.Fill) error {
	resp, err := h.Origin.Fetch(ctx, resolved.OriginURL, cond)
	if err != nil {
		h.revalidations.Failed(h.revalidatePolicy(), originHost(resolved))
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	h.revalidations.Note(h.revalidatePolicy(), originHost(resolved), resp.StatusCode, nil)

	switch resp.StatusCode {
	case http.StatusNotModified:
		_, _ = io.Copy(io.Discard, resp.Body)
		return h.touch(ctx, resolved.Key)

	case http.StatusNotFound, http.StatusGone:
		_, _ = io.Copy(io.Discard, resp.Body)
		return errOriginNotFound

	case http.StatusOK:
		body, err := h.storeResponseBody(ctx, resolved, resp, immutable, fl)
		if err != nil {
			return err
		}

		if body != nil {
			h.updateIndexFromBody(resolved, body)
		}

		return nil

	default:
		_, _ = io.Copy(io.Discard, resp.Body)
		return l10n.D.Errorf("the mirror answered %d for %s", resp.StatusCode, resolved.OriginURL)
	}
}

// storeResponseBody hashes and writes resp.Body to the Store, verifying it
// against any known expected hash first. It also buffers and returns the
// body when resolved.ArchivePath is under dists/ — Release/InRelease/
// Packages/Sources content the caller should try to parse for index
// population, whether fetched by a plain revalidated path or a
// by-hash/**/<hex> one (dists/**/by-hash/** is PolicyImmutable, but it is
// very much still index content: apt fetches Packages/Sources by-hash
// whenever Acquire-By-Hash is enabled, which both real Debian and Ubuntu
// archives advertise — confirmed via internal/integration's podman-backed
// test). pool/** blobs return a nil body, since they're never index
// content and are the one case worth avoiding a full in-memory buffer for
// (they can be tens to hundreds of MB).
func (h *Handler) storeResponseBody(ctx context.Context, resolved cachekey.Resolved, resp *origin.Response, immutable bool, fl *fill.Fill) ([]byte, error) {
	expected, haveExpected := resolved.KnownHash, resolved.HasKnownHash
	if !haveExpected {
		var err error

		expected, haveExpected, err = h.Index.ExpectedHash(ctx, resolved.ArchiveID, resolved.ArchivePath)
		if err != nil {
			return nil, err
		}
	}

	algo := apt.AlgoSHA256
	if haveExpected {
		algo = expected.Algo
	}

	hasher := newHasher(algo)

	writer, err := h.Store.Create(ctx, resolved.Key)
	if err != nil {
		return nil, err
	}

	defer func() { _ = writer.Discard() }()

	var buf *bytes.Buffer

	var dst io.Writer = writer

	if fl != nil {
		// Readers tailing this fill may start as soon as Begin returns.
		fl.Begin(store.ObjectMeta{Size: resp.Size, ETag: resp.ETag, LastModified: resp.LastModified}, writer)

		dst = fl.Writer(writer)
	}

	dst = io.MultiWriter(dst, hasher)

	if strings.HasPrefix(resolved.ArchivePath, distsPrefix) {
		buf = &bytes.Buffer{}
		dst = io.MultiWriter(dst, buf)
	}

	n, err := io.Copy(dst, resp.Body)
	if err != nil {
		return nil, err
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	if haveExpected {
		if !strings.EqualFold(sum, expected.Hex) {
			h.logger().Error(i18n.MarkForTranslation("not caching a download that does not match its hash"),
				logkey.Key, resolved.Key, "algo", algo, logkey.Expected, expected.Hex, logkey.Got, sum)

			if fl != nil {
				// Clients tailing this fill still get the origin's bytes.
				fl.Abandon(h.fillDrainTimeout())
			}

			return nil, errHashMismatch
		}
	} else {
		h.logger().Warn(i18n.MarkForTranslation("caching an apt file without a known hash to check it against"), logkey.Key, resolved.Key)
	}

	meta := store.ObjectMeta{
		Size:         n,
		ETag:         resp.ETag,
		LastModified: resp.LastModified,
		StoredAt:     h.now(),
		ContentHash:  algo + ":" + sum,
		Immutable:    immutable,
	}
	if err := writer.Commit(ctx, meta); err != nil {
		return nil, err
	}

	if buf != nil {
		return buf.Bytes(), nil
	}

	return nil, nil
}

// contentHashStillExpected reports whether the currently cached object
// described by meta still matches the index's most recently learned
// expected hash for resolved.ArchivePath. It returns true (nothing to
// contradict) when no expected hash is known yet for that path — the same
// "gap, not an error" stance storeResponseBody takes on first fetch — so
// this only ever turns a fresh entry stale, never blocks caching an
// unverifiable one.
//
// This exists because Index.ExpectedHash is refreshed as soon as a
// Release/InRelease fetch is reparsed, independently of this object's own
// RevalidateTTL clock: without this check, a Packages/Sources object
// already known (via the index) to be superseded could still be served
// straight from the TTL-fresh fast path, or have its TTL silently
// extended by a 304 from an origin whose Last-Modified lags its own
// content — see docs/design/apt.md's stale-dists-cache gap.
func (h *Handler) contentHashStillExpected(ctx context.Context, resolved cachekey.Resolved, meta store.ObjectMeta) bool {
	expected, ok, err := h.Index.ExpectedHash(ctx, resolved.ArchiveID, resolved.ArchivePath)
	if err != nil || !ok {
		return true
	}

	return contentHashMatches(meta.ContentHash, expected)
}

// contentHashMatches compares a stored ObjectMeta.ContentHash
// ("<algo>:<hex>", as built in storeResponseBody) against an apt.Hash,
// case-insensitively on both parts. A mismatched algorithm (e.g. the
// index now reports a stronger hash type than the one this object was
// last verified against) is treated as a mismatch too: worst case, that
// forces one avoidable-but-harmless refetch that re-verifies and
// re-records the object under the newer algorithm.
func contentHashMatches(contentHash string, expected apt.Hash) bool {
	algo, hex, ok := strings.Cut(contentHash, ":")
	if !ok {
		return true
	}

	return strings.EqualFold(algo, expected.Algo) && strings.EqualFold(hex, expected.Hex)
}

// touch refreshes the StoredAt on the object at key, so a 304 response
// resets the RevalidateTTL window without rewriting the (possibly large)
// body.
func (h *Handler) touch(ctx context.Context, key string) error {
	meta, err := h.Store.Stat(ctx, key)
	if err != nil {
		return err
	}

	meta.StoredAt = h.now()

	return h.Store.UpdateMeta(ctx, key, meta)
}

// updateIndexFromBody parses body as a Release/InRelease/Packages/Sources
// file and records its hashes in the index. Parse failures are logged, not
// returned as request errors: the response has already been cached and
// served correctly regardless.
//
// A by-hash/**/<hex> path (resolved.HasKnownHash) has no filename to key
// off of, so it's identified by directory shape instead — see
// componentKindFromByHashPath. Everything else is identified by its actual
// filename.
//
// Only the uncompressed and gzip-compressed forms are parsed; .xz (which
// modern apt prefers for Packages/Sources) is not decompressed in v1,
// since Go's standard library has no xz reader. Those files are still
// cached and served byte-for-byte correctly — they just don't populate the
// index as a side effect of being fetched. Pool files referenced from an
// xz-only suite instead get their expected hash from that suite's Release
// file (docs/design/apt.md §2.3), which is always plain text; pool files
// referenced only from a suite's by-hash Packages.xz (never fetched
// uncompressed or as .gz by the client) remain an acknowledged gap.
func (h *Handler) updateIndexFromBody(resolved cachekey.Resolved, body []byte) {
	if resolved.HasKnownHash {
		h.updateIndexFromByHashBody(resolved, body)
		return
	}

	base := path.Base(resolved.ArchivePath)

	var err error

	switch base {
	case "Release", "InRelease":
		var rf *apt.ReleaseFile

		if rf, err = apt.ParseReleaseFile(bytes.NewReader(body)); err == nil {
			suiteDir := strings.TrimSuffix(strings.TrimPrefix(resolved.ArchivePath, distsPrefix), "/"+base)
			h.Index.UpdateRelease(resolved.ArchiveID, suiteDir, rf)
		}
	case "Packages":
		var entries []apt.IndexEntry
		if entries, err = apt.ParsePackagesIndex(bytes.NewReader(body)); err == nil {
			h.Index.UpdateEntries(resolved.ArchiveID, entries)
		}
	case "Packages.gz":
		var entries []apt.IndexEntry
		if entries, err = decodeGzip(body, apt.ParsePackagesIndex); err == nil {
			h.Index.UpdateEntries(resolved.ArchiveID, entries)
		}
	case "Sources":
		var entries []apt.IndexEntry
		if entries, err = apt.ParseSourcesIndex(bytes.NewReader(body)); err == nil {
			h.Index.UpdateEntries(resolved.ArchiveID, entries)
		}
	case "Sources.gz":
		var entries []apt.IndexEntry
		if entries, err = decodeGzip(body, apt.ParseSourcesIndex); err == nil {
			h.Index.UpdateEntries(resolved.ArchiveID, entries)
		}
	default:
		return
	}

	if err != nil {
		h.logger().Warn(i18n.MarkForTranslation(cannotParseIndexMsg), logkey.Path, resolved.ArchivePath, logkey.Error, err)
	}
}

// gzipMagic is the two-byte gzip stream header (RFC 1952 §2.3.1).
var gzipMagic = []byte{0x1f, 0x8b}

// xzMagic is the six-byte xz stream header magic (the xz file format spec
// §2.1.1.1). Recognized only so we can silently decline to parse it (no
// stdlib xz reader — see updateIndexFromBody and docs/design/apt.md §4.2),
// rather than feeding compressed bytes to the Packages/Sources stanza parser
// and logging a confusing parse error.
var xzMagic = []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}

// updateIndexFromByHashBody handles a dists/**/by-hash/<ALGO>/<hex> fetch,
// which (per the real Debian/Ubuntu archive layout — docs/design/apt.md §2.2,
// confirmed via internal/integration's podman-backed test) is always a
// Packages or Sources index, but arrives with no filename to identify it
// by. The component-<arch>/component-source directory immediately above
// by-hash/ tells us which; the compression, if any, is sniffed from magic
// bytes rather than a filename extension.
func (h *Handler) updateIndexFromByHashBody(resolved cachekey.Resolved, body []byte) {
	kind := componentKindFromByHashPath(resolved.ArchivePath)
	if kind == "" {
		return
	}

	data := body

	switch {
	case bytes.HasPrefix(body, gzipMagic):
		var err error
		if data, err = gunzipBytes(body); err != nil {
			h.logger().Warn(i18n.MarkForTranslation("cannot decompress an apt index, so the hashes it lists are not used"), logkey.Path, resolved.ArchivePath, logkey.Error, err)
			return
		}
	case bytes.HasPrefix(body, xzMagic):
		return // no stdlib xz reader; see docs/design/apt.md §4.2
	}

	var err error

	switch kind {
	case indexKindPackages:
		var entries []apt.IndexEntry
		if entries, err = apt.ParsePackagesIndex(bytes.NewReader(data)); err == nil {
			h.Index.UpdateEntries(resolved.ArchiveID, entries)
		}
	case indexKindSources:
		var entries []apt.IndexEntry
		if entries, err = apt.ParseSourcesIndex(bytes.NewReader(data)); err == nil {
			h.Index.UpdateEntries(resolved.ArchiveID, entries)
		}
	}

	if err != nil {
		h.logger().Warn(i18n.MarkForTranslation(cannotParseIndexMsg), logkey.Path, resolved.ArchivePath, logkey.Error, err)
	}
}

// indexKindPackages and indexKindSources are the by-hash component kinds
// componentKindFromByHashPath recognizes.
const (
	indexKindPackages = "packages"
	indexKindSources  = "sources"
)

// componentKindFromByHashPath returns indexKindPackages or indexKindSources
// based on the directory a by-hash/ segment sits under (docs/design/apt.md
// §2.2: "<component>/binary-<arch>/... by-hash/..." vs.
// "<component>/source/... by-hash/..."), or "" if archivePath doesn't
// match either shape.
func componentKindFromByHashPath(archivePath string) string {
	segs := strings.Split(archivePath, "/")
	for i, seg := range segs {
		if seg != "by-hash" || i == 0 {
			continue
		}

		switch {
		case strings.HasPrefix(segs[i-1], "binary-"):
			return indexKindPackages
		case segs[i-1] == "source":
			return indexKindSources
		}
	}

	return ""
}

func decodeGzip(body []byte, parse func(io.Reader) ([]apt.IndexEntry, error)) ([]apt.IndexEntry, error) {
	gz, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	defer func() { _ = gz.Close() }()

	return parse(gz)
}

func gunzipBytes(body []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	defer func() { _ = gz.Close() }()

	return io.ReadAll(gz)
}

func newHasher(algo string) hash.Hash {
	switch algo {
	case apt.AlgoSHA512:
		return sha512.New()
	case apt.AlgoSHA1:
		return sha1.New()
	case apt.AlgoMD5Sum, apt.AlgoMD5:
		return md5.New()
	default:
		return sha256.New()
	}
}

// storeBodyLength is how many bytes of the committed cache entry meta
// serveFromStore sends in answer to r.
func storeBodyLength(r *http.Request, meta store.ObjectMeta) int64 {
	return httprange.BodyLength(r, meta.Size, meta.ETag, meta.LastModified)
}

// serveFromStore writes the response headers and body (or the requested
// byte range) from a committed cache entry.
func (h *Handler) serveFromStore(w http.ResponseWriter, r *http.Request, key string, meta store.ObjectMeta) {
	w.Header().Set(httpheader.AcceptRanges, httpheader.Bytes)

	if meta.ETag != "" {
		w.Header().Set(httpheader.ETag, meta.ETag)
	}

	if !meta.LastModified.IsZero() {
		w.Header().Set(httpheader.LastModified, meta.LastModified.UTC().Format(http.TimeFormat))
	}

	httprange.ServeStored(w, r, h.Store, key, meta.Size, meta.ETag, meta.LastModified)
}

// passthrough proxies a request straight to the origin without caching:
// used for PolicyPassthroughOnly requests, and as the fallback when a
// fetch's content failed hash verification (docs/design/apt.md §8 step 7).
func (h *Handler) passthrough(w http.ResponseWriter, r *http.Request, resolved cachekey.Resolved) {
	reqlog.SetOutcome(r, reqlog.OutcomePassthrough)

	cond := origin.ConditionalHeaders{IfNoneMatch: r.Header.Get(httpheader.IfNoneMatch)}

	if v := r.Header.Get(httpheader.IfModifiedSince); v != "" {
		if t, err := http.ParseTime(v); err == nil {
			cond.IfModifiedSince = t
		}
	}

	if rng, ok := httprange.Parse(r.Header.Get(httpheader.Range)); ok {
		cond.Range = &rng
		cond.IfRange = r.Header.Get(httpheader.IfRange)
	}

	resp, err := h.Origin.Fetch(r.Context(), resolved.OriginURL, cond)
	if err != nil {
		http.Error(w, "cannot fetch from upstream: "+err.Error(), http.StatusBadGateway)
		return
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.ETag != "" {
		w.Header().Set(httpheader.ETag, resp.ETag)
	}

	if !resp.LastModified.IsZero() {
		w.Header().Set(httpheader.LastModified, resp.LastModified.UTC().Format(http.TimeFormat))
	}

	// A 304 has no body, and a Content-Length on it would have to be the
	// full representation's length (RFC 9110 §8.6), not the 0 Go reports
	// for the empty body (gitlab.com/zygoon/pkgproxy#35).
	if resp.Size >= 0 && resp.StatusCode != http.StatusNotModified {
		w.Header().Set(httpheader.ContentLength, strconv.FormatInt(resp.Size, 10))
	}

	if resp.AcceptRanges {
		w.Header().Set(httpheader.AcceptRanges, httpheader.Bytes)
	}

	if resp.ContentRange != "" {
		w.Header().Set(httpheader.ContentRange, resp.ContentRange)
	}

	w.WriteHeader(resp.StatusCode)

	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, resp.Body)
	}
}

// passthroughFallback is passthrough's counterpart for the hash-mismatch
// case: the origin fetch itself is deduplicated (h.fallbacks), so
// concurrent requests hitting the same mismatching path share one buffered
// origin fetch instead of each independently re-fetching. It has a group
// of its own: a cache fetch arriving meanwhile must not join it, as it
// would find nothing cached afterwards.
//
// Unlike passthrough's direct stream-through, this reads the full origin
// body into memory so every waiter — each of which may have sent its own
// Range header — can be served from the one shared result.
func (h *Handler) passthroughFallback(w http.ResponseWriter, r *http.Request, resolved cachekey.Resolved) {
	reqlog.SetOutcome(r, reqlog.OutcomePassthrough)

	v, err, _ := h.fallbacks.Do(resolved.Key, func() (*bufferedResponse, error) {
		resp, err := h.Origin.Fetch(context.WithoutCancel(r.Context()), resolved.OriginURL, origin.ConditionalHeaders{})
		if err != nil {
			return nil, err
		}

		defer func() { _ = resp.Body.Close() }()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}

		return &bufferedResponse{
			statusCode:   resp.StatusCode,
			body:         body,
			etag:         resp.ETag,
			lastModified: resp.LastModified,
			acceptRanges: resp.AcceptRanges,
		}, nil
	})
	if err != nil {
		http.Error(w, "cannot fetch from upstream: "+err.Error(), http.StatusBadGateway)
		return
	}

	writeBufferedResponse(w, r, v)
}

// bufferedResponse is an origin response read fully into memory so it can
// be fanned out to multiple passthroughFallback callers.
type bufferedResponse struct {
	statusCode   int
	body         []byte
	etag         string
	lastModified time.Time
	acceptRanges bool
}

func writeBufferedResponse(w http.ResponseWriter, r *http.Request, br *bufferedResponse) {
	if br.etag != "" {
		w.Header().Set(httpheader.ETag, br.etag)
	}

	if !br.lastModified.IsZero() {
		w.Header().Set(httpheader.LastModified, br.lastModified.UTC().Format(http.TimeFormat))
	}

	if br.acceptRanges {
		w.Header().Set(httpheader.AcceptRanges, httpheader.Bytes)
	}

	if rng, ok := httprange.Requested(r, br.etag, br.lastModified); ok && br.statusCode == http.StatusOK {
		if start, end, ok := rng.Bounds(int64(len(br.body))); ok {
			httprange.SetContentRange(w.Header(), start, end, int64(len(br.body)))
			w.WriteHeader(http.StatusPartialContent)

			if r.Method != http.MethodHead {
				_, _ = w.Write(br.body[start : end+1])
			}

			return
		}
	}

	w.Header().Set(httpheader.ContentLength, strconv.FormatInt(int64(len(br.body)), 10))
	w.WriteHeader(br.statusCode)

	if r.Method != http.MethodHead {
		_, _ = w.Write(br.body)
	}
}
