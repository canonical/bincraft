// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

func TestMaxAge(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"":                              0,
		"no-cache":                      0,
		"max-age=0":                     0,
		"max-age=bogus":                 0,
		"public, max-age=86400":         86400 * time.Second,
		"max-age=3600, must-revalidate": time.Hour,
		"PUBLIC, MAX-AGE=60":            time.Minute,
		"max-age=1, max-age=2":          time.Second,
		"max-age=0, max-age=300":        0,
		"max-age=bogus, max-age=300":    0,
		"max-age=-5, max-age=300":       0,
	} {
		header := http.Header{}
		if value != "" {
			header.Set("Cache-Control", value)
		}

		if got := maxAge(header); got != want {
			t.Errorf("maxAge(%q) = %v, want %v", value, got, want)
		}
	}
}

// The first max-age decides even when it is on an earlier header line.
func TestMaxAge_FirstOccurrenceAcrossHeaderLines(t *testing.T) {
	header := http.Header{}
	header.Add("Cache-Control", "public, max-age=60")
	header.Add("Cache-Control", "max-age=3600")

	if got := maxAge(header); got != time.Minute {
		t.Errorf("maxAge = %v, want the first one, a minute", got)
	}

	header = http.Header{}
	header.Add("Cache-Control", "max-age=0")
	header.Add("Cache-Control", "max-age=3600")

	if got := maxAge(header); got != 0 {
		t.Errorf("maxAge = %v, want none: a later line does not override the first", got)
	}
}

// fakeClock lets a test move the handler's time by hand.
type fakeClock struct{ now atomic.Int64 }

func (c *fakeClock) Now() time.Time          { return time.Unix(0, c.now.Load()) }
func (c *fakeClock) Advance(d time.Duration) { c.now.Add(int64(d)) }

func newClockedHarness(t *testing.T) (*testHarness, *fakeClock) {
	t.Helper()

	h := newTestHarness(t)
	clock := new(fakeClock)
	clock.now.Store(time.Now().UnixNano())
	h.handler.Now = clock.Now
	h.handler.RevalidateTTL = 5 * time.Minute

	return h, clock
}

func (h *testHarness) get(t *testing.T, path string, headers map[string]string) (*http.Response, string) {
	t.Helper()

	resp := h.do(t, http.MethodGet, path, nil, headers)
	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	return resp, string(body)
}

// TestCatalogue_LivesForWhatTheStoreAnnounces confirms the TTL of a
// cached entry is the store's max-age, not RevalidateTTL: the names
// catalogue says a day, and revalidating it every five minutes is what got
// the store to rate-limit us.
func TestCatalogue_LivesForWhatTheStoreAnnounces(t *testing.T) {
	h, clock := newClockedHarness(t)

	const path = "/api/v1/snaps/names?confinement=strict%2Cclassic"

	h.handleCounting("/api/v1/snaps/names", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/hal+json")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = io.WriteString(w, `{"_embedded":{"clickindex:package":[]}}`)
	})

	h.get(t, path, nil)
	clock.Advance(23 * time.Hour)
	h.get(t, path, nil)

	if got := h.hitCount("/api/v1/snaps/names"); got != 1 {
		t.Fatalf("origin hits after 23h = %d, want 1 (max-age is a day)", got)
	}

	clock.Advance(2 * time.Hour)
	h.get(t, path, nil)

	if got := h.hitCount("/api/v1/snaps/names"); got != 2 {
		t.Errorf("origin hits after 25h = %d, want 2 (revalidated once past max-age)", got)
	}
}

// TestCatalogue_ConcurrentMissesShareOneFetch confirms a burst of clients
// asking for the same catalogue (a fleet of VMs starting together) costs
// the store one request, not one each.
func TestCatalogue_ConcurrentMissesShareOneFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		release := make(chan struct{})

		h.handleCounting("/api/v1/snaps/names", func(w http.ResponseWriter, r *http.Request) {
			<-release

			w.Header().Set("Content-Type", "application/hal+json")
			_, _ = io.WriteString(w, `{"_embedded":{"clickindex:package":[]}}`)
		})

		const clients = 6

		bodies := make(chan string, clients)

		for range clients {
			go func() {
				resp, err := h.client.Get(h.snapSrv.URL + "/api/v1/snaps/names?confinement=strict")
				if err != nil {
					bodies <- err.Error()

					return
				}

				defer func() { _ = resp.Body.Close() }()

				b, _ := io.ReadAll(resp.Body)
				bodies <- string(b)
			}()
		}

		// Every client is waiting on the one fetch.
		synctest.Wait()
		close(release)

		for range clients {
			if got := <-bodies; got != `{"_embedded":{"clickindex:package":[]}}` {
				t.Errorf("client got %q", got)
			}
		}

		if got := h.hitCount("/api/v1/snaps/names"); got != 1 {
			t.Errorf("origin hits = %d, want 1 for %d concurrent clients", got, clients)
		}
	})
}

// TestCatalogue_ServesTheExpiredEntryWhenTheStoreCannotAnswer confirms an
// expired entry beats the store's 429 or 5xx, or no answer at all, and
// that the failure is not cached: the next request after the store
// recovers revalidates.
func TestCatalogue_ServesTheExpiredEntryWhenTheStoreCannotAnswer(t *testing.T) {
	for name, fail := range map[string]func(http.ResponseWriter){
		"429": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "<h1>429 Too Many Requests</h1>")
		},
		"503": func(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) },
	} {
		t.Run(name, func(t *testing.T) {
			h, clock := newClockedHarness(t)

			var down atomic.Bool

			h.handleCounting("/api/v1/snaps/sections", func(w http.ResponseWriter, r *http.Request) {
				if down.Load() {
					fail(w)

					return
				}

				w.Header().Set("Content-Type", "application/hal+json")
				_, _ = io.WriteString(w, `{"sections":[]}`)
			})

			h.get(t, "/api/v1/snaps/sections", nil)
			clock.Advance(time.Hour)
			down.Store(true)

			resp, body := h.get(t, "/api/v1/snaps/sections", nil)
			if resp.StatusCode != http.StatusOK || body != `{"sections":[]}` {
				t.Fatalf("while the store fails: %d %q, want the expired entry", resp.StatusCode, body)
			}

			down.Store(false)
			h.get(t, "/api/v1/snaps/sections", nil)

			if got := h.hitCount("/api/v1/snaps/sections"); got != 3 {
				t.Errorf("origin hits = %d, want 3 (fetch, failed revalidation, revalidation after recovery)", got)
			}
		})
	}
}

// TestCatalogue_StoreFailureWithNothingCachedIsRelayed confirms what the
// store said is what the client hears when there is no entry to serve in
// its place, and is not cached.
func TestCatalogue_StoreFailureWithNothingCachedIsRelayed(t *testing.T) {
	h := newTestHarness(t)

	var rateLimited atomic.Bool

	rateLimited.Store(true)

	h.handleCounting("/api/v1/snaps/names", func(w http.ResponseWriter, r *http.Request) {
		if rateLimited.Load() {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "slow down")

			return
		}

		w.Header().Set("Content-Type", "application/hal+json")
		_, _ = io.WriteString(w, `{"_embedded":{}}`)
	})

	resp, body := h.get(t, "/api/v1/snaps/names", nil)
	if resp.StatusCode != http.StatusTooManyRequests || body != "slow down" || resp.Header.Get("Retry-After") != "30" {
		t.Errorf("429 relayed as %d %q (Retry-After %q), want it unchanged", resp.StatusCode, body, resp.Header.Get("Retry-After"))
	}

	rateLimited.Store(false)

	if resp, _ := h.get(t, "/api/v1/snaps/names", nil); resp.StatusCode != http.StatusOK {
		t.Errorf("after the store recovered: %d, want 200 (the 429 was cached)", resp.StatusCode)
	}
}

// TestCatalogue_UnreachableStoreServesTheExpiredEntry is the same when
// there is no answer at all.
func TestCatalogue_UnreachableStoreServesTheExpiredEntry(t *testing.T) {
	h, clock := newClockedHarness(t)

	// A transport that refuses every request stands in for a store that
	// cannot be reached.
	unreachable := new(offline.Switch)
	h.handler.Transport = unreachable.Transport(h.handler.Transport)

	h.handleCounting("/v2/snaps/info/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"hello"}`)
	})

	h.get(t, "/v2/snaps/info/hello", nil)
	clock.Advance(time.Hour)
	unreachable.Set(true)

	resp, body := h.get(t, "/v2/snaps/info/hello", nil)
	if resp.StatusCode != http.StatusOK || body != `{"name":"hello"}` {
		t.Errorf("unreachable store: %d %q, want the expired entry", resp.StatusCode, body)
	}
}

// TestCacheable_HEADIsFetchedAsGETAndDoesNotPoisonTheCache confirms a HEAD
// does not make an empty answer the one every GET is given, from the cache
// or from the fetch it shared.
func TestCacheable_HEADIsFetchedAsGETAndDoesNotPoisonTheCache(t *testing.T) {
	h := newTestHarness(t)

	var methods []string

	h.handleCounting("/v2/snaps/info/hello", func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"hello"}`)
	})

	resp := h.do(t, http.MethodHead, "/v2/snaps/info/hello", nil, nil)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK || resp.ContentLength != int64(len(`{"name":"hello"}`)) {
		t.Errorf("HEAD = %d, length %d, want 200 and the length of the body", resp.StatusCode, resp.ContentLength)
	}

	if _, body := h.get(t, "/v2/snaps/info/hello", nil); body != `{"name":"hello"}` {
		t.Errorf("GET after HEAD = %q, want the whole body from the cache", body)
	}

	if len(methods) != 1 || methods[0] != http.MethodGet {
		t.Errorf("the store saw %v, want one GET", methods)
	}
}

// TestCacheable_PerClientHeadersAreNotSentToTheStore confirms a fetch that
// other requests may share does not carry what one client asked for.
func TestCacheable_PerClientHeadersAreNotSentToTheStore(t *testing.T) {
	h := newTestHarness(t)

	var seen http.Header

	h.handleCounting("/v2/snaps/info/hello", func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"hello"}`)
	})

	resp, body := h.get(t, "/v2/snaps/info/hello", map[string]string{
		"If-None-Match": `"x"`, "If-Modified-Since": "Sat, 01 Jan 2000 00:00:00 GMT", "Range": "bytes=2-", "If-Range": `"x"`, "X-Ubuntu-Series": "16",
	})

	if resp.StatusCode != http.StatusOK || body != `{"name":"hello"}` {
		t.Errorf("= %d %q, want the whole body", resp.StatusCode, body)
	}

	for _, k := range []string{"If-None-Match", "If-Modified-Since", "Range", "If-Range"} {
		if seen.Get(k) != "" {
			t.Errorf("the store was sent %s: %q", k, seen.Get(k))
		}
	}

	if seen.Get("X-Ubuntu-Series") != "16" {
		t.Errorf("the headers that select the answer were not sent: %v", seen)
	}
}

// TestCacheable_AResponseOverTheLimitIsAnErrorAndNotCached confirms a body
// that does not fit is not truncated, relayed and cached as if it were the
// answer.
func TestCacheable_AResponseOverTheLimitIsAnErrorAndNotCached(t *testing.T) {
	old := maxFetchedBody
	maxFetchedBody = 64

	t.Cleanup(func() { maxFetchedBody = old })

	h := newTestHarness(t)

	h.handleCounting("/api/v1/snaps/names", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/hal+json")
		_, _ = io.WriteString(w, `{"_embedded":{"clickindex:package":[`+strings.Repeat(`{"package_name":"x"},`, 20)+`{}]}}`)
	})

	for range 2 {
		if resp, _ := h.get(t, "/api/v1/snaps/names", nil); resp.StatusCode != http.StatusBadGateway {
			t.Errorf("status = %d, want 502", resp.StatusCode)
		}
	}

	if got := h.hitCount("/api/v1/snaps/names"); got != 2 {
		t.Errorf("origin hits = %d, want 2: the truncated answer must not be cached", got)
	}
}

func TestRefresh_ABodyOverTheLimitIs413(t *testing.T) {
	h, _, _ := newRefreshStore(t, nil)

	resp := h.do(t, http.MethodPost, refreshPath, []byte(strings.Repeat("x", maxRefreshBody+1)), refreshHeaders)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over the limit: %d, want 413", resp.StatusCode)
	}
}
