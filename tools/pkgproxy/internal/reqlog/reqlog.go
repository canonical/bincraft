// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package reqlog provides an http.Handler wrapper that logs one access-log
// line per request, after the wrapped Handler has finished serving it.
package reqlog

import (
	"bufio"
	"context"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
)

// Wrap returns a Handler that serves every request through next and then
// logs it at Info level via logger: method, request-target (r.RequestURI,
// the raw target as sent by the client — correct for apt's absolute-URI
// and CONNECT authority-form requests as well as snap/go/lxd's
// origin-form ones, unlike reconstructing from r.URL), remote address,
// response status, response body bytes written, and how long next took.
// A response with a 5xx status is logged at Error level instead, and
// carries a "response" attribute: the start of its body (at most
// maxLoggedBody bytes, valid UTF-8), when that is plain text. Bodies that
// are compressed or not textual are not logged. The body may be relayed
// from the origin verbatim, so it can contain whatever the origin put in
// it, including sensitive data; it is logged for diagnosis only.
//
// The response is wrapped only to observe the status/byte count next
// writes; the wrapper also implements http.Hijacker and http.Flusher,
// delegating to the underlying ResponseWriter when it supports them, so
// it doesn't break proxy.Handler's CONNECT tunnel (which hijacks the
// connection) or the streaming blob paths in lxdproxy/snapproxy (which
// flush eagerly).
func Wrap(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		lw := &loggingWriter{ResponseWriter: w, status: http.StatusOK}
		h := new(handlerName)
		o := new(outcome)
		x := new(extraAttrs)

		ctx := context.WithValue(r.Context(), handlerNameKey{}, h)
		ctx = context.WithValue(ctx, extraAttrsKey{}, x)
		next.ServeHTTP(lw, r.WithContext(context.WithValue(ctx, outcomeKey{}, o)))

		attrs := []any{
			logkey.Method, r.Method,
			logkey.URL, r.RequestURI,
			logkey.RemoteAddr, r.RemoteAddr,
		}

		if *h != "" {
			attrs = append(attrs, logkey.Handler, string(*h))
		}

		// A failed request nothing claimed an outcome for is an error.
		if *o == "" && lw.status >= http.StatusBadRequest {
			*o = OutcomeError
		}

		if *o != "" {
			attrs = append(attrs, logkey.Outcome, string(*o))
		}

		attrs = append(attrs,
			logkey.Status, lw.status,
			logkey.Bytes, lw.bytes,
			logkey.Duration, time.Since(start),
		)
		attrs = append(attrs, (*x)...)

		// A server error says why in its body (the error text of a failed
		// cache lookup, or what the origin answered); the access line
		// would otherwise only say that it happened.
		level := slog.LevelInfo

		if lw.status >= http.StatusInternalServerError {
			level = slog.LevelError

			if resp := responseDetail(lw.head); resp != "" {
				attrs = append(attrs, logkey.Response, resp)
			}
		}

		logger.Log(r.Context(), level, i18n.MarkForTranslation("handled request"), attrs...)
	})
}

// responseDetail turns the captured start of a body into the value logged
// as the response attribute: valid UTF-8 (a rune cut by the size limit is
// dropped, other invalid bytes are replaced) without surrounding space.
func responseDetail(head []byte) string {
	for i := 1; i < utf8.UTFMax && i <= len(head); i++ {
		if utf8.RuneStart(head[len(head)-i]) {
			if !utf8.FullRune(head[len(head)-i:]) {
				head = head[:len(head)-i]
			}

			break
		}
	}

	return strings.TrimSpace(strings.ToValidUTF8(string(head), "\uFFFD"))
}

// textual reports whether a body of the given Content-Type, or, when none
// is declared, starting with first, is text fit for a log line.
func textual(contentType string, first []byte) bool {
	if contentType == "" {
		return strings.HasPrefix(http.DetectContentType(first), textMediaPrefix)
	}

	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}

	// application/json, application/xml and structured syntax suffixes such as
	// application/problem+json all end in the format name.
	return strings.HasPrefix(mediaType, textMediaPrefix) ||
		strings.HasSuffix(mediaType, "/json") || strings.HasSuffix(mediaType, "+json") ||
		strings.HasSuffix(mediaType, "/xml") || strings.HasSuffix(mediaType, "+xml")
}

// handlerNameKey is the context key under which Wrap passes a
// *handlerName down to the wrapped Handler.
type handlerNameKey struct{}

// handlerName is the name SetHandler records for Wrap's log line.
type handlerName string

// SetHandler records name (e.g. "docker") as the handler that served r,
// logged by Wrap as the "handler" attribute — the internal dispatch
// decision (see internal/gateway), which the request line alone does not
// always reveal: snap store and container registry requests both arrive
// as "/v2/...". It is a no-op for a request not served through Wrap.
// The last call wins, so an outer router can name a fallback and an inner
// one refine it.
func SetHandler(r *http.Request, name string) {
	if h, ok := r.Context().Value(handlerNameKey{}).(*handlerName); ok {
		*h = handlerName(name)
	}
}

// Outcomes name how a request was served, as logged by Wrap in the
// "outcome" attribute. The values are stable: scripts grep for them.
const (
	// OutcomeHit: served from the cache without contacting the origin.
	OutcomeHit = "hit"
	// OutcomeRevalidated: the origin was consulted about a cached entry,
	// which was then served (refreshed or confirmed unchanged).
	OutcomeRevalidated = "revalidated"
	// OutcomeStale: the origin could not be reached, so the cached entry
	// was served although it is due for revalidation.
	OutcomeStale = "stale"
	// OutcomeFetched: fetched from the origin, saved to the cache and
	// served.
	OutcomeFetched = "fetched"
	// OutcomeJoined: waited for, or followed, another request's fetch from
	// the origin, which saved the entry to the cache.
	OutcomeJoined = "joined"
	// OutcomePassthrough: relayed from the origin and not cached.
	OutcomePassthrough = "passthrough"
	// OutcomeSynthesised: answered by pkgproxy itself from what it had
	// recorded, because it was not contacting the origin.
	OutcomeSynthesised = "synthesised"
	// OutcomeTunnel: a blind CONNECT tunnel to the origin.
	OutcomeTunnel = "tunnel"
	// OutcomeError: the request failed (assumed by Wrap for any 4xx or
	// 5xx response nothing recorded an outcome for).
	OutcomeError = "error"
)

// outcomeKey is the context key under which Wrap passes an *outcome down to
// the wrapped Handler.
type outcomeKey struct{}

// outcome is the value SetOutcome records for Wrap's log line.
type outcome string

// SetOutcome records how r was served (one of the Outcome constants),
// logged by Wrap as the "outcome" attribute. It is a no-op for a request
// not served through Wrap. The last call wins.
func SetOutcome(r *http.Request, name string) {
	if o, ok := r.Context().Value(outcomeKey{}).(*outcome); ok {
		*o = outcome(name)
	}
}

// extraAttrsKey is the context key under which Wrap passes an *extraAttrs
// down to the wrapped Handler.
type extraAttrsKey struct{}

// extraAttrs are the key, value pairs SetAttr adds to Wrap's log line.
type extraAttrs []any

// SetAttr adds the attribute key=value to r's log line, after the ones
// Wrap always logs: what a handler did for the request beyond answering
// it. It is a no-op for a request not served through Wrap. The line is
// logged when the handler returns, so an attribute set after the response
// was written, of work done after it, is on it too.
func SetAttr(r *http.Request, key string, value any) {
	if x, ok := r.Context().Value(extraAttrsKey{}).(*extraAttrs); ok {
		*x = append(*x, key, value)
	}
}

// loggingWriter wraps an http.ResponseWriter to capture the status code
// and byte count of what next actually wrote, defaulting to 200 (net/
// http's own implicit-status behavior) when WriteHeader is never called
// explicitly — e.g. a hijacked CONNECT tunnel, which writes its "200
// Connection Established" line straight to the raw connection instead.
type loggingWriter struct {
	http.ResponseWriter

	status      int
	bytes       int64
	wroteHeader bool

	// head is the start of the body, up to maxLoggedBody bytes, kept for
	// the log line of a server error.
	head []byte

	// decided is set once the first body write of a server error has
	// settled whether the body is captured at all; capture is the result.
	decided, capture bool
}

// maxLoggedBody bounds how much of a server error's body is logged.
const maxLoggedBody = 512

// textMediaPrefix starts every text media type, which is always fit to log.
const textMediaPrefix = "text/"

func (w *loggingWriter) WriteHeader(status int) {
	if !w.wroteHeader {
		w.status = status
		w.wroteHeader = true
	}

	w.ResponseWriter.WriteHeader(status)
}

func (w *loggingWriter) Write(b []byte) (int, error) {
	w.wroteHeader = true

	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)

	if w.status >= http.StatusInternalServerError && !w.decided {
		w.decided = true
		hdr := w.Header()
		w.capture = hdr.Get("Content-Encoding") == "" && textual(hdr.Get("Content-Type"), b)
	}

	if w.capture && len(w.head) < maxLoggedBody {
		w.head = append(w.head, b[:min(n, maxLoggedBody-len(w.head))]...)
	}

	return n, err
}

// Hijack lets a wrapped proxy.Handler still serve CONNECT tunnels, which
// require hijacking the underlying connection — see docs/design/apt.md §3.
func (w *loggingWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, l10n.D.Errorf(logmsg.CannotTakeOverConnection)
	}

	return hijacker.Hijack()
}

// Unwrap lets http.ResponseController reach the underlying connection, for
// the handlers that set deadlines or flush through it.
func (w *loggingWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Flush lets the streaming blob paths in lxdproxy/snapproxy still flush
// headers eagerly ahead of a large body.
func (w *loggingWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}
