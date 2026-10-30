// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
)

const (
	namesPath = "/api/v1/snaps/names"
	namesBody = `{"_embedded":{"clickindex:package":[]}}`
)

// syncBuffer is a log destination that handlers on many goroutines write.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func (b *syncBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.buf.Reset()
}

// logged makes h's handler log to the returned buffer, as the daemon does
// (the access log through reqlog), and returns a server for it.
func logged(t *testing.T, h *testHarness) (*syncBuffer, *httptest.Server) {
	t.Helper()

	buf := new(syncBuffer)
	logger := slog.New(slog.NewTextHandler(buf, nil))
	h.handler.Logger = logger

	return buf, httptest.NewTestServer(t, reqlog.Wrap(h.handler, logger))
}

func serveNames(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/hal+json")
	_, _ = io.WriteString(w, namesBody)
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestFetch_OneClientsHeadersDoNotShapeTheSharedAnswer confirms the
// validators and Range of one client do not reach the store, whoever of
// the clients waiting for the same fetch started it: the answer goes to
// all of them, and would be a 304 or a part of the body for those who did
// not ask for one.
func TestFetch_OneClientsHeadersDoNotShapeTheSharedAnswer(t *testing.T) {
	conditional := map[string]string{
		"If-None-Match":       `"abc"`,
		"If-Modified-Since":   "Mon, 02 Jan 2006 15:04:05 GMT",
		"If-Range":            `"abc"`,
		"Range":               "bytes=0-4",
		"If-Match":            `"abc"`,
		"If-Unmodified-Since": "Mon, 02 Jan 2006 15:04:05 GMT",
	}

	for name, order := range map[string][2]bool{
		"conditional client first": {true, false},
		"plain client first":       {false, true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newTestHarness(t)
				release := make(chan struct{})

				var mu sync.Mutex

				var seen []http.Header

				h.handleCounting(namesPath, func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					seen = append(seen, r.Header.Clone())
					mu.Unlock()

					<-release

					if r.Header.Get("If-None-Match") != "" || r.Header.Get("Range") != "" {
						w.WriteHeader(http.StatusNotModified)

						return
					}

					serveNames(w, r)
				})

				type answer struct {
					status int
					body   string
				}

				answers := make(chan answer, 2)

				for _, withHeaders := range order {
					go func() {
						var headers map[string]string
						if withHeaders {
							headers = conditional
						}

						resp, body := h.get(t, namesPath, headers)
						answers <- answer{resp.StatusCode, body}
					}()

					synctest.Wait()
				}

				close(release)

				for range 2 {
					if got := <-answers; got.status != http.StatusOK || got.body != namesBody {
						t.Errorf("client got %d %q, want 200 and the whole body", got.status, got.body)
					}
				}

				if got := h.hitCount(namesPath); got != 1 {
					t.Fatalf("origin hits = %d, want 1", got)
				}

				mu.Lock()
				defer mu.Unlock()

				for k := range conditional {
					if v := seen[0].Get(k); v != "" {
						t.Errorf("the store was sent %s: %s", k, v)
					}
				}
			})
		})
	}
}

// TestFetch_HeadCachesTheBody confirms a HEAD, which the GET routes also
// match, neither sends nor caches an empty body: the store is asked with a
// GET and the entry serves a later GET in full.
func TestFetch_HeadCachesTheBody(t *testing.T) {
	h := newTestHarness(t)

	var method atomic.Value

	h.handleCounting(namesPath, func(w http.ResponseWriter, r *http.Request) {
		method.Store(r.Method)
		serveNames(w, r)
	})

	resp := h.do(t, http.MethodHead, namesPath, nil, nil)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200", resp.StatusCode)
	}

	if got := method.Load(); got != http.MethodGet {
		t.Errorf("the store was asked with %v, want GET", got)
	}

	if _, body := h.get(t, namesPath, nil); body != namesBody {
		t.Errorf("GET after HEAD = %q, want the whole body", body)
	}

	if got := h.hitCount(namesPath); got != 1 {
		t.Errorf("origin hits = %d, want 1 (the GET was a hit)", got)
	}
}

// TestFetch_JoinerLeavingDoesNotStopTheFetch confirms a client that hangs
// up stops waiting at once, and does not take the fetch, which others
// wait for, with it.
func TestFetch_JoinerLeavingDoesNotStopTheFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		release := make(chan struct{})

		h.handleCounting(namesPath, func(w http.ResponseWriter, r *http.Request) {
			<-release
			serveNames(w, r)
		})

		answer := make(chan string, 1)

		go func() {
			_, body := h.get(t, namesPath, nil)
			answer <- body
		}()

		synctest.Wait()

		ctx, cancel := context.WithCancel(t.Context())
		gone := make(chan error, 1)

		go func() {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.snapSrv.URL+namesPath, nil)

			resp, err := h.client.Do(req)
			if resp != nil {
				_ = resp.Body.Close()
			}

			gone <- err
		}()

		synctest.Wait()
		cancel()

		if err := <-gone; err == nil {
			t.Error("the client that hung up got an answer")
		}

		synctest.Wait()
		close(release)

		if body := <-answer; body != namesBody {
			t.Errorf("the client that stayed got %q", body)
		}

		if got := h.hitCount(namesPath); got != 1 {
			t.Errorf("origin hits = %d, want 1", got)
		}
	})
}

// TestFetch_StoreThatStopsAnsweringIsGivenUp confirms the shared fetch
// ends on a timeout of its own, as no client's cancellation ends it.
func TestFetch_StoreThatStopsAnsweringIsGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		h.handler.FetchTimeout = 10 * time.Second
		buf, srv := logged(t, h)

		h.handleCounting(namesPath, func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		})

		start := time.Now()

		resp, err := srv.Client().Get(srv.URL + namesPath)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusBadGateway {
			t.Errorf("status = %d, want 502", resp.StatusCode)
		}

		if took := time.Since(start); took != 10*time.Second {
			t.Errorf("gave up after %v, want 10s", took)
		}

		if !strings.Contains(buf.String(), "cannot fetch from upstream") {
			t.Errorf("the failure was not logged:\n%s", buf)
		}
	})
}

// TestFetch_OversizedBodyIsAnErrorNotATruncation confirms a response that
// exceeds the limit is refused whole, not cut short and cached, and that
// one exactly as large as the limit is not.
func TestFetch_OversizedBodyIsAnErrorNotATruncation(t *testing.T) {
	saved := maxFetchedBody
	maxFetchedBody = 16

	t.Cleanup(func() { maxFetchedBody = saved })

	h := newTestHarness(t)

	var size atomic.Int64

	size.Store(17)

	h.handleCounting(namesPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(bytes.Repeat([]byte("x"), int(size.Load())))
	})

	if resp, _ := h.get(t, namesPath, nil); resp.StatusCode != http.StatusBadGateway {
		t.Errorf("oversized: status = %d, want 502", resp.StatusCode)
	}

	size.Store(16)

	resp, body := h.get(t, namesPath, nil)
	if resp.StatusCode != http.StatusOK || len(body) != 16 {
		t.Errorf("at the limit: %d with %d bytes, want 200 with 16 (nothing was cached from the failure)", resp.StatusCode, len(body))
	}
}

// TestFetch_UnreachableStoreWithNothingCachedIs502 confirms a client is
// told, and the journal too, when there is no answer and no entry to
// stand in for it.
func TestFetch_UnreachableStoreWithNothingCachedIs502(t *testing.T) {
	h := newTestHarness(t)
	buf, srv := logged(t, h)

	h.handler.Transport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	})

	resp, err := srv.Client().Get(srv.URL + namesPath)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", resp.StatusCode)
	}

	if log := buf.String(); !strings.Contains(log, "cannot fetch from upstream") || !strings.Contains(log, "unexpected EOF") {
		t.Errorf("the failure was not logged:\n%s", log)
	}
}

// TestFetch_Outcomes confirms the access log tells the request that
// fetched from those that joined it, and the answer served from an
// expired entry because the store failed, and that the last also warns.
func TestFetch_Outcomes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, clock := newClockedHarness(t)
		buf, srv := logged(t, h)
		release := make(chan struct{})

		var down atomic.Bool

		h.handleCounting(namesPath, func(w http.ResponseWriter, r *http.Request) {
			if down.Load() {
				w.WriteHeader(http.StatusTooManyRequests)

				return
			}

			<-release
			serveNames(w, r)
		})

		get := func() {
			resp, err := srv.Client().Get(srv.URL + namesPath)
			if err != nil {
				t.Error(err)

				return
			}

			_ = resp.Body.Close()
		}

		for range 3 {
			go get()
			synctest.Wait()
		}

		close(release)
		synctest.Wait()

		log := buf.String()
		if got, want := strings.Count(log, "outcome=fetched"), 1; got != want {
			t.Errorf("fetched outcomes = %d, want %d:\n%s", got, want, log)
		}

		if got, want := strings.Count(log, "outcome=joined"), 2; got != want {
			t.Errorf("joined outcomes = %d, want %d:\n%s", got, want, log)
		}

		clock.Advance(48 * time.Hour)
		down.Store(true)
		buf.Reset()
		get()

		log = buf.String()
		if !strings.Contains(log, "outcome=stale") {
			t.Errorf("no stale outcome:\n%s", log)
		}

		if !strings.Contains(log, "level=WARN") || !strings.Contains(log, "serving the cached copy") || !strings.Contains(log, "status=429") {
			t.Errorf("no stale warning naming the status:\n%s", log)
		}
	})
}

// TestFetch_OfflineMissIs502UnderTheMiddleware503 confirms what the cache
// cannot answer while offline fails as every other side's does: the
// handler reports an unreachable upstream (502), and the offline
// middleware turns that into the 503 that says nothing was attempted. What
// is cached is still served.
func TestFetch_OfflineMissIs502UnderTheMiddleware503(t *testing.T) {
	h := newTestHarness(t)

	sw := new(offline.Switch)
	h.handler.Transport = sw.Transport(h.handler.Transport)
	h.handler.Offline = sw
	h.handleCounting("/api/v1/snaps/sections", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/hal+json")
		_, _ = io.WriteString(w, `{"sections":[]}`)
	})
	h.handleCounting(namesPath, serveNames)

	h.get(t, "/api/v1/snaps/sections", nil)
	sw.Set(true)

	if resp, body := h.get(t, "/api/v1/snaps/sections", nil); resp.StatusCode != http.StatusOK || body != `{"sections":[]}` {
		t.Errorf("cached while offline: %d %q, want it served", resp.StatusCode, body)
	}

	if resp, _ := h.get(t, namesPath, nil); resp.StatusCode != http.StatusBadGateway {
		t.Errorf("miss while offline: status = %d, want 502 from the handler", resp.StatusCode)
	}

	wrapped := httptest.NewTestServer(t, offline.Middleware(sw, h.handler))

	resp, err := wrapped.Client().Get(wrapped.URL + namesPath)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "" {
		t.Errorf("miss while offline under the middleware: %d (Retry-After %q), want 503 without one", resp.StatusCode, resp.Header.Get("Retry-After"))
	}

	if got := h.hitCount(namesPath); got != 0 {
		t.Errorf("origin hits for the miss = %d, want 0", got)
	}
}

func TestStripHopByHop(t *testing.T) {
	h := http.Header{}
	h.Add("Connection", "close, X-Hop")
	h.Add("Connection", "  x-other ,,")
	h.Set("Keep-Alive", "timeout=5")
	h.Set("Te", "trailers")
	h.Set("X-Hop", "1")
	h.Set("X-Other", "2")
	h.Set("X-End-To-End", "3")

	stripHopByHop(h)

	if got := h.Get("X-End-To-End"); got != "3" {
		t.Errorf("X-End-To-End = %q, want it kept", got)
	}

	for _, k := range []string{"Connection", "Keep-Alive", "Te", "X-Hop", "X-Other"} {
		if v := h.Values(k); len(v) != 0 {
			t.Errorf("%s = %q, want it removed", k, v)
		}
	}
}

// TestFetch_HeadersNamedInConnectionAreNotRelayed confirms a header the
// client names in Connection does not reach the store, and one the store
// names in its Connection does not reach the client: both are hop-by-hop
// (RFC 9110 section 7.6.1), and the fetch is shared by many clients.
func TestFetch_HeadersNamedInConnectionAreNotRelayed(t *testing.T) {
	h := newTestHarness(t)

	var seen atomic.Value

	h.handleCounting(namesPath, func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Header.Clone())
		w.Header().Set("Connection", "X-Store-Hop")
		w.Header().Set("X-Store-Hop", "from the store")
		w.Header().Set("X-Store-End-To-End", "kept")
		serveNames(w, r)
	})

	resp, body := h.get(t, namesPath, map[string]string{
		"Connection":   "X-Client-Hop",
		"X-Client-Hop": "from the client",
		"X-Client-End": "kept",
	})
	if body != namesBody {
		t.Fatalf("body = %q, want the names", body)
	}

	if got := resp.Header.Get("X-Store-Hop"); got != "" {
		t.Errorf("the client got X-Store-Hop = %q, want it dropped", got)
	}

	if got := resp.Header.Get("X-Store-End-To-End"); got != "kept" {
		t.Errorf("the client got X-Store-End-To-End = %q, want it kept", got)
	}

	got, _ := seen.Load().(http.Header)
	if v := got.Get("X-Client-Hop"); v != "" {
		t.Errorf("the store got X-Client-Hop = %q, want it dropped", v)
	}

	if v := got.Get("X-Client-End"); v != "kept" {
		t.Errorf("the store got X-Client-End = %q, want it kept", v)
	}
}
