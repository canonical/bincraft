// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package snapproxy caches .snap package downloads and snap assertions by
// acting as a real origin snapd talks to directly (via the
// SNAPPY_FORCE_API_URL environment override), relaying and rewriting the
// rest of the Snap Store API v2. This is a reverse-relay, not a forward
// proxy like internal/proxy: the snap store is HTTPS-only with no
// plain-HTTP fallback, so a blind CONNECT tunnel can't cache it, and
// TLS-terminating MITM was ruled out (against project philosophy, and
// snapd is known to detect and reject TLS interception on its store
// connection). See docs/design/snap.md.
package snapproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha3"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/fill"
	"gitlab.com/zygoon/pkgproxy/internal/flight"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/httprange"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/snap"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// DefaultRevalidateTTL is how long a cached info/assertion entry is
// served without contacting the store, mirroring
// proxy.DefaultRevalidateTTL's role for apt's dists/**.
const DefaultRevalidateTTL = 5 * time.Minute

// Request headers that select a different store response (headerSeries,
// headerStore and the keyedHeaders: see infoKey) or carry a credential
// (headerAuth, headerDeviceAuth: see userAuthenticated and
// brandStoreSession).
const (
	headerSeries       = "Snap-Device-Series"
	headerArch         = "Snap-Device-Architecture"
	headerClassic      = "Snap-Classic"
	headerCapabilities = "Snap-Device-Capabilities"
	headerStore        = "Snap-Device-Store"
	headerAuth         = "Authorization"
	headerDeviceAuth   = "Snap-Device-Authorization"
)

// keyedHeaders maps the request headers, besides series and store, that
// make infoKey's cache key differ to the (x- prefixed) parameter name
// they are keyed under.
//
// Note that Snap-Device-Capabilities was added here when find began to be
// cached: it changes infoKey for every info request that carries it (snapd
// sends it), so the info entries cached before that upgrade are not found
// again, once: one miss per snap, answered by the store, then cached under
// the new key. The old entries stay, unreferenced (nothing is evicted, docs/design.md §1).
var keyedHeaders = map[string]string{
	headerArch:                 "x-arch",
	headerClassic:              "x-classic",
	headerCapabilities:         "x-capabilities",
	"Snap-Accept-Delta-Format": "x-delta-format",
}

// defaultStoreID is the store snapd talks to unless a device is set up for
// another: the public one.
const defaultStoreID = "ubuntu"

// userAuthenticated reports whether r carries a user's macaroon
// (Authorization): what the store answers it can show the user's private
// snaps, so it is kept only when it shows none (see serveCacheable and
// recordRefresh).
func userAuthenticated(r *http.Request) bool {
	return r.Header.Get(headerAuth) != ""
}

// brandStoreSession reports whether r carries a device session on a brand
// store, so that what the store answers it may be restricted to that
// store's devices, and is neither served from the cache nor saved to it,
// nor recorded.
//
// A device session (Snap-Device-Authorization) says which device asks and
// not which snaps it may see, and snapd sends it on every request but the
// catalogue's once the device has registered a serial, which is what every
// Ubuntu Core and brand device has. On the public store it changes nothing
// a cache needs to know. On a brand store (Snap-Device-Store names it) what
// the store shows may be restricted, so it does count there.
func brandStoreSession(r *http.Request) bool {
	if r.Header.Get(headerDeviceAuth) == "" {
		return false
	}

	id := r.Header.Get(headerStore)

	return id != "" && id != defaultStoreID
}

// Log messages reused across the download and relay paths.
const (
	hashMismatchMsg           = "not caching a snap that does not match its hash"
	cannotFetchSnapBlobMsg    = "cannot fetch a snap"
	cannotCacheRelayedRespMsg = "cannot cache a Snap Store answer"
)

// Handler is the snap-store reverse-relay's http.Handler. Unlike
// proxy.Handler, it expects normal relative-path requests against a
// fixed upstream (StoreURL) — snapd is pointed at it directly, not
// tunneled through it.
type Handler struct {
	Store store.Store
	// StoreURL is the real upstream Snap Store base, e.g.
	// https://api.snapcraft.io.
	StoreURL *url.URL
	// ExternalURL overrides the base URL embedded in rewritten
	// download/assertion links. Empty means derive it per-request as
	// "http://" + r.Host — the address snapd actually used to reach
	// this handler via SNAPPY_FORCE_API_URL.
	ExternalURL string
	// RevalidateTTL is how long a cached info/assertion entry is served
	// without revalidation. Zero means DefaultRevalidateTTL.
	RevalidateTTL time.Duration

	// FetchTimeout bounds one shared fetch from the store (see
	// serveCacheable). Zero means DefaultFetchTimeout.
	FetchTimeout time.Duration

	// Offline, when on, freezes RevalidateTTL (see offline.Switch.TTL):
	// no entry is ever revalidated. The upstream itself is refused by the
	// Transport (or Dial) the caller built from the same Switch. Nil means
	// always online.
	Offline *offline.Switch
	// Transport is used both for the JSON API relay leg and for direct
	// blob fetches. Nil means http.DefaultTransport.
	Transport http.RoundTripper
	// Now returns the current time; overridable for tests. Nil means
	// time.Now.
	Now func() time.Time
	// Logger receives diagnostic events. Nil means slog.Default().
	Logger *slog.Logger

	// Stats records cache hit/fetch counters and snap name/revision
	// associations for internal/statsapi. Nil means don't record — see
	// proxy.Handler.Stats's doc comment for why this is an optional
	// field rather than a required constructor argument.
	Stats *stats.Recorder

	muxOnce sync.Once
	mux     *http.ServeMux

	reverseOnce sync.Once
	reverse     *httputil.ReverseProxy

	fills fill.Group // blob downloads in progress, keyed by hash

	recordLocks keyedMutex // serialises recording an answer, per key

	// flights are the cacheable fetches in progress (see serveCacheable).
	flights flight.Group[*fetched]

	// assertionFormats is the max-format clients last asked for each
	// assertion type with (type name to int; see assertionFormat).
	assertionFormats sync.Map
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

func (h *Handler) fetchTimeout() time.Duration {
	if h.FetchTimeout > 0 {
		return h.FetchTimeout
	}

	return DefaultFetchTimeout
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

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.serveMux().ServeHTTP(w, r)
}

func (h *Handler) serveMux() *http.ServeMux {
	h.muxOnce.Do(func() {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /v2/download/sha3-384/{hex}", h.serveDownload)
		mux.HandleFunc("GET /v2/assertions/{type}/{rest...}", h.serveAssertion)
		mux.HandleFunc("GET /v2/snaps/info/{name}", h.serveInfo)
		mux.HandleFunc("POST /v2/snaps/refresh", h.serveRefresh)
		mux.HandleFunc("GET /v2/snaps/find", h.serveFind)
		h.registerV1(mux)
		// Anything else (an endpoint this package doesn't specifically
		// know about) is still relayed and rewritten, uncached — the
		// snap-analog of PolicyPassthroughOnly, so an unanticipated
		// request doesn't just 404.
		mux.HandleFunc("/", h.serveRelay)
		h.mux = mux
	})

	return h.mux
}

func (h *Handler) serveRelay(w http.ResponseWriter, r *http.Request) {
	h.relay(w, r)
}

func (h *Handler) serveInfo(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	key := infoKey(name, r.URL.Query(), r.Header)
	h.serveCacheable(w, r, key, false, &userAnswers{public: infoIsPublic})
}

// serveFind serves GET /v2/snaps/find as a cacheable fetch, as it is: what
// the store answers is for anyone who asks the same, and says so, with a
// Cache-Control: max-age of five minutes, which is how long such an answer is
// kept. So what was found once is found again while the store is not asked
// or cannot answer (offline, an open breaker, a 429), which is the point; and
// being a fetch like info's, concurrent identical searches share one request.
// A search of private snaps is for a user, and is relayed: so is one whose
// private= is anything but a false (private=false is what a client that spells
// out the default sends, and is cached), as the store may read a value this
// does not understand as true.
func (h *Handler) serveFind(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	if private := q.Get("private"); private != "" {
		if isPrivate, err := strconv.ParseBool(private); err != nil || isPrivate {
			h.relay(w, r)

			return
		}
	}

	h.serveCacheable(w, r, findKey(q, r.Header), false, &userAnswers{public: findIsPublic})
}

func (h *Handler) serveAssertion(w http.ResponseWriter, r *http.Request) {
	assertionType := r.PathValue("type")
	q := r.URL.Query()
	hasSequence := q.Get(snap.QuerySequence) != ""
	mut, recognized := snap.MutabilityFor(assertionType, hasSequence)
	immutable := recognized && mut == snap.AssertionImmutable
	key := assertionKey(r.URL.Path, q)

	if n, err := strconv.Atoi(q.Get(snap.QueryMaxFormat)); err == nil {
		h.assertionFormats.Store(assertionType, n)
	}

	// An assertion carries no word of whether its snap is private, so
	// a user's is fetched as anyone's.
	h.serveCacheable(w, r, key, immutable, &userAnswers{anonymous: true})
}

// infoKey builds the cache key for a snap info request: the snap name,
// the request's query string in full (fields=, architecture=, ... all
// select a genuinely different response, so any variation must be a
// different cache entry, not a collision), and the
// Snap-Device-Series/Snap-Device-Store header values when non-default
// (almost every fleet sends the same values for both, so the common case
// shouldn't pay for a query-string suffix; prefixed with "x-" so they
// can never collide with a real query parameter of the same name), and
// the Snap-Device-Architecture, Snap-Classic and Snap-Accept-Delta-Format
// values when present, which also select a different response. The
// query-derived suffix is hashed (see hashExtra) rather than embedded
// raw: a real `snap info <name>` always sends a canonical ~26-name
// "fields=" parameter alone worth ~280 bytes, which — appended straight
// to the snap name as one path-component filename — exceeds ext4/tmpfs's
// 255-byte NAME_MAX and made every info request fail with "file name too
// long" once fslocal's objects/.../info/ directory already existed (i.e.
// immediately, in steady-state use — reproduced live against a real
// pkgproxy instance's populated cache directory, gitlab.com/zygoon/
// pkgproxy#20). fslocal.Store.Stat correctly turns that OS error into a
// hard failure (it isn't ErrNotFound), which serveCacheable in turn
// surfaces as a 500 to the client — the fix belongs here, in how the key
// is built, not in fslocal.
func infoKey(name string, query url.Values, header http.Header) string {
	key := "info/" + name
	extra := url.Values{}

	for k, vs := range query {
		for _, v := range vs {
			extra.Add(k, v)
		}
	}

	addHeaderKeys(extra, header)

	if len(extra) > 0 {
		key += "?" + hashExtra(extra.Encode())
	}

	return key
}

// addHeaderKeys adds to extra, a query that is to be hashed into a cache
// key, the request headers that select a different response: the series
// and store when not the default ones (almost every fleet sends the same, so
// the common case does not pay for a suffix), and keyedHeaders. Their names
// start with "x-", so they cannot collide with a query parameter.
func addHeaderKeys(extra url.Values, header http.Header) {
	if series := header.Get(headerSeries); series != "" && series != snap.DeviceSeries {
		extra.Set("x-series", series)
	}

	if storeID := header.Get(headerStore); storeID != "" && storeID != defaultStoreID {
		extra.Set("x-store", storeID)
	}

	for hdr, param := range keyedHeaders {
		if v := header.Get(hdr); v != "" {
			extra.Set(param, v)
		}
	}
}

// findKey builds the cache key for a find request. The store answers what
// it is asked in a way that does not depend on how it was asked: "HELLO" and
// "hello", "text  editor" and "text editor" got byte-identical answers
// (observed 2026-10-18), and the order of the fields is no more than a
// spelling, so a query that differs in those is the same key. Every other
// parameter, and the headers that select a response, tell requests apart.
//
// The normalisation is ASCII only, on purpose: the store was observed to fold
// the case and the white space of ASCII, and nothing is known of how it treats
// the rest, so "É" and "é" stay two keys (a second fetch, never a wrong
// answer), and so do terms set apart by a no-break space.
func findKey(query url.Values, header http.Header) string {
	extra := url.Values{}

	for k, vs := range query {
		switch k {
		case "q":
			for _, v := range vs {
				extra.Add(k, normalizeTerm(v))
			}
		case "fields":
			var fields []string

			for _, v := range vs {
				for f := range strings.SplitSeq(v, ",") {
					// "title,,version" and "title, version" are
					// the fields title and version.
					if f = strings.TrimSpace(f); f != "" {
						fields = append(fields, f)
					}
				}
			}

			slices.Sort(fields)

			extra.Set(k, strings.Join(slices.Compact(fields), ","))
		default:
			for _, v := range vs {
				extra.Add(k, v)
			}
		}
	}

	addHeaderKeys(extra, header)

	return "find/" + hashExtra(extra.Encode())
}

// normalizeTerm lowercases the ASCII letters of a search term and collapses
// its ASCII white space (see findKey).
func normalizeTerm(term string) string {
	folded := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}

		return r
	}, term)

	return strings.Join(strings.FieldsFunc(folded, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v'
	}), " ")
}

// hashExtra returns a fixed-length (64 hex chars), filesystem-safe
// digest of a query string, so a store key built from client-supplied
// query parameters (see infoKey) never risks exceeding a filesystem's
// per-component name-length limit regardless of how many/how long the
// parameters a real client sends turn out to be. Not a security
// boundary — collisions would just mean an unlikely, harmless cache
// mix-up — so a cryptographically-strong hash's collision resistance
// isn't the point; sha256 is used simply because it's already in the
// standard library and produces a comfortably short, fixed-size digest.
func hashExtra(raw string) string {
	sum := sha256.Sum256([]byte(raw))

	return hex.EncodeToString(sum[:])
}

// assertionKey builds the cache key for an assertion request: the
// request path suffix after /v2/assertions/ (pkgproxy doesn't need to
// understand each type's primary-key field layout to use it as an
// opaque key), plus sequence/max-format when present — both select a
// specific response representation, not just a filter.
func assertionKey(urlPath string, q url.Values) string {
	key := "assertions/" + strings.TrimPrefix(urlPath, snap.PathAssertionsPrefix)

	extra := url.Values{}
	if v := q.Get(snap.QuerySequence); v != "" {
		extra.Set(snap.QuerySequence, v)
	}

	if v := q.Get(snap.QueryMaxFormat); v != "" {
		extra.Set(snap.QueryMaxFormat, v)
	}

	if len(extra) > 0 {
		key += "?" + extra.Encode()
	}

	return key
}

// serveCacheable serves a GET that may be answered from the local cache
// (info, assertion and catalogue responses), falling back to a fetched and
// cached response on a miss or an expired entry. immutable entries, once
// cached, are never revalidated; others live for what the store announced
// (Cache-Control: max-age), or RevalidateTTL — the same two-tier model
// proxy.serveCached uses for apt's dists/**.
//
// Concurrent misses for the same key share one fetch: the store
// rate-limits by request rate, from the one address every client of this
// proxy shares, and the catalogue it is asked for is not small. When the
// store cannot answer (an error, 429 or 5xx) and an expired entry exists,
// that entry is served.
//
// A request with a user's macaroon is answered from the cache as any
// other, as only answers anyone may see are cached; how a miss is fetched
// for it is what forUser says (see userAnswers). With no forUser, or for
// a device session on a brand store, the request is relayed, neither
// served from nor saved to the cache. Its download URLs are still
// rewritten, so the blobs, which the store hands out by unguessable
// signed URL and which are cached by their hash alone, still go through
// the cache.
func (h *Handler) serveCacheable(w http.ResponseWriter, r *http.Request, key string, immutable bool, forUser *userAnswers) {
	user := userAuthenticated(r)
	if brandStoreSession(r) || (user && forUser == nil) {
		h.relay(w, r)
		return
	}

	anonymous := user && forUser.anonymous

	ctx := r.Context()

	meta, err := h.Store.Stat(ctx, key)
	have := err == nil

	switch {
	case have:
		if immutable || h.now().Sub(meta.StoredAt) < h.entryTTL(meta) {
			reqlog.SetOutcome(r, reqlog.OutcomeHit)
			h.serveFromStore(w, r, key, meta)

			return
		}
	case errors.Is(err, store.ErrNotFound):
		// fall through to the store
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	d := &cacheDecision{key: key, immutable: immutable}
	externalBase := h.externalBaseFor(r)
	flight := storeKey(key, externalBase)

	if user && !anonymous {
		// What the store answers a user may show their private snaps:
		// it is kept only if it shows none, and no other client joins
		// the fetch, which is shared with that user's alone.
		d.public = forUser.public
		flight += "\x00" + r.Header.Get(headerAuth)
	}

	// The fetch is shared by every request for key that arrives while it
	// runs, so it must not be cancelled with the one that started it; a
	// timeout of its own ends a store that stops answering. It works on a
	// clone of r, which its owner may be done with by the time it reads it.
	// Each request waits for it only as long as its client does.
	fr := r.Clone(context.WithoutCancel(ctx))
	if anonymous {
		// Asked as anyone: what the store answers is what anyone gets.
		fr.Header.Del(headerAuth)
	}

	var res *fetched

	// Only the request whose function runs fetched; the others joined it.
	var led atomic.Bool

	select {
	case <-ctx.Done():
		return
	case out := <-h.flights.DoChan(flight, func() (*fetched, error) {
		led.Store(true)

		fctx, cancel := context.WithTimeout(fr.Context(), h.fetchTimeout())
		defer cancel()

		return h.fetch(fctx, fr, nil, d, externalBase, nil)
	}):
		res, err = out.Val, out.Err
	}

	switch {
	case have && (err != nil || res.failed()):
		// The store cannot answer (or will not: it rate-limits us), but
		// the expired entry can. Nothing remembers the failure, so the
		// next request asks the store again: backing off after a 429 or
		// an error belongs with the circuit breaker
		// (gitlab.com/zygoon/pkgproxy#57).
		h.logger().Warn(i18n.MarkForTranslation(logmsg.StaleServed), logkey.Key, key, fetchFailure(res, err))
		reqlog.SetOutcome(r, reqlog.OutcomeStale)
		h.serveFromStore(w, r, key, meta)
	case err != nil:
		if errors.Is(err, offline.ErrOffline) {
			// The fetch may have been made with another request's context.
			offline.NoteRefused(ctx)
		}

		h.logger().Error(i18n.MarkForTranslation(logmsg.CannotFetchFromUpstream), logkey.Key, key, logkey.Error, err)
		http.Error(w, logmsg.CannotFetchFromUpstream, http.StatusBadGateway)
	case anonymous && res.status != http.StatusOK:
		// The store does not give it to anyone: the user may see it,
		// so ask as the user, and keep nothing.
		h.relay(w, r)
	default:
		if led.Load() {
			reqlog.SetOutcome(r, reqlog.OutcomeFetched)
		} else {
			reqlog.SetOutcome(r, reqlog.OutcomeJoined)
		}

		writeFetched(w, res)
	}
}

// fetchFailure is the log attribute that says why a fetch failed: its
// transport error, or the status the store answered with.
func fetchFailure(res *fetched, err error) slog.Attr {
	if err != nil {
		return slog.Any(logkey.Error, err)
	}

	return slog.Int(logkey.Status, res.status)
}

// serveFromStore answers r from the committed cache entry at key.
func (h *Handler) serveFromStore(w http.ResponseWriter, r *http.Request, key string, meta store.ObjectMeta) {
	contentType := meta.ContentType
	if contentType == "" {
		contentType = contentTypeForKey(key)
	}

	httprange.ServeObject(w, r, h.Store, key, meta, contentType)
}

// contentTypeForKey infers a stored object's Content-Type from its key
// prefix (see the key schemes in infoKey/assertionKey/serveDownload)
// rather than adding a field to the shared store.ObjectMeta, which apt
// has no use for.
func contentTypeForKey(key string) string {
	switch {
	case strings.HasPrefix(key, "assertions/"):
		return "application/x.ubuntu.assertion"
	case strings.HasPrefix(key, "info/"), strings.HasPrefix(key, "find/"):
		return httpheader.JSON
	default:
		return httpheader.OctetStream
	}
}

// serveDownload serves a rewritten blob URL: from cache on a hit, else
// resolved via the pending-download record (pending.go) and fetched
// directly from its real origin URL, hash-verified against the hex in
// the request path before being admitted to the cache.
//
// A GET miss joins (or starts) the blob's fill (internal/fill), the same
// mechanism as apt's pool/** and the registry's blobs: every client,
// including Range resumes, follows the download as it is written. That is
// a correctness fix, not an optimization: answering only once the whole
// blob was fetched, hashed and committed sent no bytes at all — not even
// headers — for that long, and a real large snap (Firefox, 2026-08-19)
// took long enough that snapd gave up waiting for response headers and
// aborted the install. A blob that does not hash to what the store
// promised is not cached, but clients still get the origin's bytes
// unmodified, as apt's do (docs/design/apt.md §8 step 7): snapd verifies the
// sha3-384 itself. A HEAD miss is answered from the pending record
// without fetching anything.
func (h *Handler) serveDownload(w http.ResponseWriter, r *http.Request) {
	hexHash := strings.ToLower(r.PathValue("hex"))
	key := "sha3-384/" + hexHash
	ctx := r.Context()

	meta, err := h.Store.Stat(ctx, key)
	if err == nil {
		reqlog.SetOutcome(r, reqlog.OutcomeHit)
		h.Stats.RecordSnapBlobServe(hexHash, meta.Size, httprange.ObjectBodyLength(r, meta), true)
		h.serveFromStore(w, r, key, meta)

		return
	}

	if !errors.Is(err, store.ErrNotFound) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	originURL, size, ok, err := h.resolvePending(ctx, hexHash)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if !ok {
		// No memory of this hash — the rewritten URL was never observed
		// (or pkgproxy never learned it before a restart, in a version
		// without persistence; this build does persist it, so this is
		// the "genuinely never seen" case). The client's higher-level
		// refresh/install operation will retry and get a fresh URL.
		http.NotFound(w, r)
		return
	}

	if r.Method == http.MethodHead {
		// Answered from what the store said of the blob, not fetched.
		reqlog.SetOutcome(r, reqlog.OutcomeSynthesised)
		w.Header().Set(httpheader.ContentType, httpheader.OctetStream)

		if size > 0 {
			w.Header().Set(httpheader.ContentLength, strconv.FormatInt(size, 10))
		}

		return
	}

	d := &fill.Download{
		Client:  h.httpClient(),
		URL:     originURL,
		Store:   h.Store,
		Key:     key,
		Algo:    "sha3-384",
		NewHash: func() hash.Hash { return sha3.New384() },
		Hex:     hexHash,
		Now:     h.now,

		DrainTimeout: fill.DefaultDrainTimeout,
	}

	h.fills.Serve(w, r, fill.Spec{
		Store: h.Store,
		Key:   key,
		// snapd gives up on a response whose headers are slow to come,
		// and the store already told us the size.
		Size: size,
		Fetch: func(ctx context.Context, f *fill.Fill) error {
			err := d.Fetch(ctx, f)

			switch {
			case errors.Is(err, fill.ErrHashMismatch):
				h.logger().Error(i18n.MarkForTranslation(hashMismatchMsg), logkey.Key, key, logkey.Error, err)
			case err != nil:
				h.logger().Error(i18n.MarkForTranslation(cannotFetchSnapBlobMsg), logkey.Hash, hexHash, logkey.Error, err)
			}

			return err
		},
		Cached: func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, hit bool) {
			if hit {
				reqlog.SetOutcome(r, reqlog.OutcomeHit)
			} else {
				reqlog.SetOutcome(r, reqlog.OutcomeFetched)
			}

			h.Stats.RecordSnapBlobServe(hexHash, meta.Size, httprange.ObjectBodyLength(r, meta), hit)
			h.serveFromStore(w, r, key, meta)
		},
		Streaming: func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, hit bool) {
			if hit {
				reqlog.SetOutcome(r, reqlog.OutcomeJoined)
			} else {
				reqlog.SetOutcome(r, reqlog.OutcomeFetched)
			}

			h.Stats.RecordSnapBlobServe(hexHash, meta.Size, fill.BodyLength(r, meta), hit)
			w.Header().Set(httpheader.ContentType, httpheader.OctetStream)
			w.Header().Set(httpheader.AcceptRanges, httpheader.Bytes)
		},
		Failed: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, fill.ErrHashMismatch) {
				reqlog.SetOutcome(r, reqlog.OutcomePassthrough)
				fill.Passthrough(w, r, d.Client, d.URL)

				return
			}

			http.Error(w, logmsg.CannotFetchFromUpstream, http.StatusBadGateway)
		},
	})
}

// cacheDecision says under what key and mutability a fetched response is
// saved to the cache (see fetch). Responses that are only relayed, as
// the private searches of /v2/snaps/find and the POST /v2/snaps/refresh are
// (docs/design/snap.md: a search of private snaps is for a
// user, per-client context[] makes refresh unlikely to repeat across
// machines), have none. Other finds are cached under findKey.
// userAnswers is how serveCacheable fetches what is not cached for a
// request with a user's macaroon, which the store may answer with what
// only that user may see, their private snaps.
type userAnswers struct {
	// public, when set, says whether the store's answer to the user
	// shows only public snaps, and so may be cached and given to anyone.
	// No other client joins the user's fetch.
	public func([]byte) bool
	// anonymous asks the store without the macaroon instead, as for any
	// client, and caches what it answers that way: what anyone gets. When
	// the store does not answer it so, the user's own request is relayed
	// and nothing is kept.
	anonymous bool
}

type cacheDecision struct {
	key       string
	immutable bool
	// public, when set, is what a body must pass to be cached: it says
	// that a user's answer shows only public snaps (see serveCacheable).
	public func([]byte) bool
}

type relayContext struct {
	externalBase string
}

type relayContextKey struct{}

// relay forwards r to the real store via the shared ReverseProxy, its
// response rewritten but not cached.
func (h *Handler) relay(w http.ResponseWriter, r *http.Request) {
	rc := relayContext{externalBase: h.externalBaseFor(r)}
	r2 := r.WithContext(context.WithValue(r.Context(), relayContextKey{}, rc))
	h.reverseProxy().ServeHTTP(w, r2)
}

// externalBaseFor is the base URL embedded in rewritten download/
// assertion links: h.ExternalURL if set, else derived from how the
// client actually reached this handler (SNAPPY_FORCE_API_URL points
// snapd at some http://host:port, which r.Host already tells us).
func (h *Handler) externalBaseFor(r *http.Request) string {
	if h.ExternalURL != "" {
		return strings.TrimSuffix(h.ExternalURL, "/")
	}

	return "http://" + r.Host
}

func (h *Handler) reverseProxy() *httputil.ReverseProxy {
	h.reverseOnce.Do(func() {
		h.reverse = &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(h.StoreURL)
				pr.Out.Host = h.StoreURL.Host
				// Never ask for a compressed body that is passed through
				// as is: modifyResponse could not parse it to rewrite
				// the URLs in it. Without the header the transport asks
				// for gzip itself and decodes it transparently.
				pr.Out.Header.Del(httpheader.AcceptEncoding)
			},
			ModifyResponse: h.modifyResponse,
			Transport:      h.transport(),
			ErrorLog:       slog.NewLogLogger(h.logger().Handler(), slog.LevelWarn),
		}
	})

	return h.reverse
}

// modifyResponse rewrites embedded download/assertion URLs in a JSON
// response body before it reaches the client. Every relayed JSON response
// gets rewritten, cacheable or not (find and refresh included), so no
// endpoint can leak an unrewritten CDN URL to the client. See rewrite.go
// for the walk itself.
func (h *Handler) modifyResponse(resp *http.Response) error {
	rc, _ := resp.Request.Context().Value(relayContextKey{}).(relayContext)

	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if err != nil {
		return err
	}

	body, _ = h.processBody(resp.Request.Context(), resp.Request, resp.StatusCode, resp.Header, body, rc.externalBase, nil)

	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Set(httpheader.ContentLength, strconv.Itoa(len(body)))

	return nil
}

// processBody makes a store response's body fit to relay and cache: it
// undoes a Content-Encoding the store applied although it was not asked
// to (see decodeBody) and rewrites the download and assertion URLs in a
// JSON body (see rewriteJSON); raw, when not nil, is given the JSON body as
// it was before the rewrite. header, the response's, loses its
// Content-Encoding when the body was decoded. encoded reports a body that
// could not be decoded: it is returned as it was, still with its
// Content-Encoding, and must not be cached, as the cache holds no
// encoding with it.
func (h *Handler) processBody(ctx context.Context, req *http.Request, status int, header http.Header, body []byte, externalBase string, raw func([]byte)) (out []byte, encoded bool) {
	if enc := header.Get(httpheader.ContentEncoding); len(splitEncodings(enc)) > 0 {
		decoded, err := decodeBody(body, enc)
		if err != nil {
			h.logger().Warn(i18n.MarkForTranslation("cannot decode a Snap Store answer; passing it on unchanged"), logkey.Error, err,
				logkey.Method, req.Method, logkey.URL, req.URL.String(), logkey.ContentEncoding, enc)

			return body, true
		}

		body = decoded

		header.Del(httpheader.ContentEncoding)
	}

	if status != http.StatusOK || !strings.Contains(header.Get(httpheader.ContentType), "json") {
		return body, false
	}

	if raw != nil {
		raw(body)
	}

	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		h.logger().Warn(i18n.MarkForTranslation("cannot parse a Snap Store answer; passing it on unchanged"), logkey.Error, err,
			logkey.Method, req.Method, logkey.URL, req.URL.String(),
			logkey.ContentEncoding, header.Get(httpheader.ContentEncoding))

		return body, false
	}

	remember := func(hexHash string, size int64, originURL, name string, revision int) {
		lower := strings.ToLower(hexHash)
		h.rememberPending(ctx, lower, size, originURL)
		h.Stats.AssociateSnap(lower, name, revision)
	}

	v = rewriteJSON(v, externalBase, remember)
	if isV1Path(req.URL.Path) {
		v = rewriteV1(v, externalBase, remember)
	}

	rewritten, err := json.Marshal(v)
	if err != nil {
		h.logger().Warn(i18n.MarkForTranslation("cannot encode a rewritten Snap Store answer; passing on the original"), logkey.Error, err,
			logkey.Method, req.Method, logkey.URL, req.URL.String())

		return body, false
	}

	return rewritten, false
}

// cacheRelayedBody persists a relayed (and possibly rewritten) response
// body verbatim: unlike apt's pool files or snap blobs, there's no
// pre-known hash to verify these small JSON/assertion bodies against —
// same "gap" acknowledged for apt's own trust root, InRelease
// (docs/design/apt.md: "the trust root; nothing lists its hash"). Failures
// are logged, not returned: the client has already received a correct
// response regardless of whether caching it succeeds.
func (h *Handler) cacheRelayedBody(ctx context.Context, d *cacheDecision, body []byte, contentType string, maxAge time.Duration) {
	meta := store.ObjectMeta{StoredAt: h.now(), Immutable: d.immutable, ContentType: contentType, MaxAge: maxAge}
	if err := store.Put(ctx, h.Store, d.key, body, meta); err != nil {
		h.logger().Warn(i18n.MarkForTranslation(cannotCacheRelayedRespMsg), logkey.Key, d.key, logkey.Error, err)
	}
}

// snapPrivacy is the part of a snap the store's answers say whether it is
// private in; snapd asks for "private" in every info, find and action.
type snapPrivacy struct {
	Private *bool `json:"private"`
}

// public reports whether the store said the snap is public.
func (p snapPrivacy) public() bool {
	return p.Private != nil && !*p.Private
}

// infoIsPublic reports whether an info answer is about a snap the store
// says is public.
func infoIsPublic(body []byte) bool {
	var info struct {
		Snap snapPrivacy `json:"snap"`
	}

	return json.Unmarshal(body, &info) == nil && info.Snap.public()
}

// findIsPublic reports whether the store says every snap a find answer
// shows is public.
func findIsPublic(body []byte) bool {
	var found struct {
		Results *[]struct {
			Snap snapPrivacy `json:"snap"`
		} `json:"results"`
	}

	if json.Unmarshal(body, &found) != nil || found.Results == nil {
		return false
	}

	for _, res := range *found.Results {
		if !res.Snap.public() {
			return false
		}
	}

	return true
}
