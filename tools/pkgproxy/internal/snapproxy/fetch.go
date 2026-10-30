// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// maxFetchedBody bounds what one cacheable store response may be: the
// biggest, the catalogue of snap names, is a couple of megabytes. It is a
// variable only so that a test need not allocate it.
var maxFetchedBody int64 = 64 << 20

// DefaultFetchTimeout bounds one shared fetch, from the request to the
// last byte of the body. It is not tied to any client: the fetch outlives
// the one that started it (see serveCacheable), so something else must
// end a store that stops answering.
const DefaultFetchTimeout = 2 * time.Minute

// conditionalHeaders are the request headers that make a response depend
// on the client's own copy or ask for a part of it. A fetch is shared by
// every client waiting for the same key, so none of them may reach the
// store: the first client's validators would turn the answer of all into
// a 304 or a partial body, or poison the cache with either.
var conditionalHeaders = []string{
	"If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since", "If-Range", "Range",
}

// fetched is one store response to a cacheable request, processed (see
// processBody) and, when it qualified, saved to the cache. It is shared
// by every request that was waiting for the same fetch.
type fetched struct {
	status int
	header http.Header
	body   []byte
}

// failed reports whether the store could not answer: it is overloaded, or
// rate-limits this address (429), so that a cached copy, however old, is
// better than what it said.
func (f *fetched) failed() bool {
	return f.status == http.StatusTooManyRequests || f.status >= http.StatusInternalServerError
}

// maxAge returns the freshness lifetime a response announces with
// Cache-Control: max-age, or zero when it announces none.
//
// The first max-age directive decides and any later one is ignored (RFC
// 9111 section 4.2.1 allows the first occurrence of a repeated directive).
// A first value that is zero, negative or not a number is not skipped in
// favour of a later one: it announces none, so the entry gets the
// handler's RevalidateTTL. That is a floor, deliberate for a shared proxy
// whose store rate-limits by request rate (see docs/design/snap.md section
// 11.2), not a reading of max-age=0 as "stale at once".
func maxAge(header http.Header) time.Duration {
	for _, v := range header.Values(httpheader.CacheControl) {
		for _, directive := range strings.Split(v, ",") {
			value, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(directive)), "max-age=")
			if !ok {
				continue
			}

			seconds, err := strconv.ParseInt(strings.Trim(value, `"`), 10, 64)
			if err != nil || seconds <= 0 {
				return 0
			}

			return time.Duration(seconds) * time.Second
		}
	}

	return 0
}

// hopByHop are the headers that concern one connection, not what is
// relayed over it.
var hopByHop = []string{
	httpheader.Connection, "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

// stripHopByHop removes from h the hop-by-hop headers: those in hopByHop
// and those the sender named in its Connection header (RFC 9110
// section 7.6.1).
func stripHopByHop(h http.Header) {
	for _, v := range h.Values(httpheader.Connection) {
		for _, name := range strings.Split(v, ",") {
			if name = strings.TrimSpace(name); name != "" {
				h.Del(name)
			}
		}
	}

	for _, k := range hopByHop {
		h.Del(k)
	}
}

// fetch GETs r's target from the store, processes the response (see
// processBody) and, when it is a 200 that can be cached, saves it under
// d.key. A transport error is returned; any status, 429 and 5xx included,
// is a result. The request is always a GET, whatever method r has (the
// body of a HEAD is as cacheable as any other). Its headers go upstream
// as the client sent them, but for Accept-Encoding (see reverseProxy), the
// hop-by-hop headers (see stripHopByHop) and the conditional and Range headers, which belong
// to one client, not to a fetch shared by many (see conditionalHeaders).
// payload, when not nil, is the body of a POST (r.Method) instead: the
// request is then not a GET. raw, when not nil, is given the JSON body as
// the store sent it, before the URLs in it are rewritten.
// r must not be used by its owner while fetch runs: pass a clone.
func (h *Handler) fetch(ctx context.Context, r *http.Request, payload []byte, d *cacheDecision, externalBase string, raw func([]byte)) (*fetched, error) {
	target := *h.StoreURL
	target.Path = strings.TrimSuffix(target.Path, "/") + r.URL.Path
	target.RawQuery = r.URL.RawQuery

	method := http.MethodGet

	var reqBody io.Reader

	if payload != nil {
		method = r.Method
		reqBody = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, target.String(), reqBody)
	if err != nil {
		return nil, err
	}

	req.Header = r.Header.Clone()

	for _, k := range slices.Concat([]string{httpheader.AcceptEncoding, httpheader.ContentLength}, conditionalHeaders) {
		req.Header.Del(k)
	}

	stripHopByHop(req.Header)

	req.Host = h.StoreURL.Host

	client := h.httpClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	defer func() { _ = resp.Body.Close() }()

	// One byte more than allowed tells a body that is exactly as large
	// as the limit from one that was cut short.
	out, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchedBody+1))
	if err != nil {
		return nil, err
	}

	if int64(len(out)) > maxFetchedBody {
		return nil, l10n.D.Errorf("cannot fetch %s: the response is larger than %d bytes", r.URL.Path, maxFetchedBody)
	}

	header := resp.Header.Clone()

	out, encoded := h.processBody(ctx, req, resp.StatusCode, header, out, externalBase, raw)

	if d != nil && !encoded && resp.StatusCode == http.StatusOK && (d.public == nil || d.public(out)) {
		h.cacheRelayedBody(ctx, d, out, header.Get(httpheader.ContentType), maxAge(header))
	}

	return &fetched{status: resp.StatusCode, header: header, body: out}, nil
}

// writeFetched answers w with f, as the store did, its body processed.
func writeFetched(w http.ResponseWriter, f *fetched) {
	out := w.Header()

	// f is shared with every request that joined the fetch; the header
	// slices are not ours to hand to a writer that may change them.
	for k, v := range f.header.Clone() {
		out[k] = v
	}

	stripHopByHop(out)

	out.Set(httpheader.ContentLength, strconv.Itoa(len(f.body)))
	w.WriteHeader(f.status)
	_, _ = w.Write(f.body)
}

// entryTTL is how long the cached entry described by meta is served
// before it is revalidated: what the store announced for it, if anything,
// else RevalidateTTL; frozen while offline.
func (h *Handler) entryTTL(meta store.ObjectMeta) time.Duration {
	if meta.MaxAge > 0 {
		return h.Offline.TTL(meta.MaxAge)
	}

	return h.ttl()
}

// storeKey separates fetches that must not share a result: the same
// cache key fetched for clients that reached this handler by different
// names gets different download URLs.
func storeKey(key, externalBase string) string {
	return key + "\x00" + url.QueryEscape(externalBase)
}
