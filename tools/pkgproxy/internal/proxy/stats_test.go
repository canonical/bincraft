// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/stats"
)

// withStats gives h's handler a stats.Recorder and returns it.
func (h *testHarness) withStats(t *testing.T) *stats.Recorder {
	t.Helper()

	rec, err := stats.Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatal(err)
	}

	h.handler.Stats = rec

	return rec
}

// statsEntry returns rec's entry for key, failing the test if it has none.
func statsEntry(t *testing.T, rec *stats.Recorder, key string) stats.Entry {
	t.Helper()

	for _, e := range rec.TopByBytesSaved(0) {
		if e.Key == key {
			return e
		}
	}

	t.Fatalf("no stats entry for %s", key)

	return stats.Entry{}
}

// TestStats_JoinedFetchIsAHit: of two requests sharing one fetch, the one
// that started it counts as a fetch and the one that joined it as a hit.
// singleflight calls the result shared for both, so going by that alone
// counted two hits and no fetch.
func TestStats_JoinedFetchIsAHit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		rec := h.withStats(t)

		const body = "Origin: Debian\n"

		release := make(chan struct{})

		h.handleCounting("/debian/dists/bookworm/Release", func(w http.ResponseWriter, r *http.Request) {
			<-release

			_, _ = w.Write([]byte(body))
		})

		const url = "http://deb.debian.org/debian/dists/bookworm/Release"

		var wg sync.WaitGroup

		get := func() {
			defer wg.Done()

			resp := h.get(t, url, nil)
			_ = mustReadAll(t, resp.Body)
			_ = resp.Body.Close()
		}

		wg.Add(2)

		go get()

		synctest.Wait() // the first request is fetching

		go get()

		synctest.Wait() // the second has joined it
		close(release)
		wg.Wait()

		e := statsEntry(t, rec, "deb.debian.org/debian/dists/bookworm/Release")
		if e.Hits != 1 || e.Fetches != 1 {
			t.Errorf("hits = %d, fetches = %d; want 1 and 1", e.Hits, e.Fetches)
		}

		if n := h.hitCount("/debian/dists/bookworm/Release"); n != 1 {
			t.Errorf("origin hits = %d, want 1", n)
		}
	})
}

// TestStats_BytesSavedIsWhatTheHitsSent: a hit saves the bytes it sends
// from the cache: the whole file for a GET, the range for a Range request,
// and nothing for a HEAD or a 304, which still count as hits.
func TestStats_BytesSavedIsWhatTheHitsSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		rec := h.withStats(t)
		content := testContent(1024)
		lastMod := time.Unix(900000000, 0).UTC().Format(http.TimeFormat) // before the bubble's clock

		h.mux.HandleFunc("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.Header().Set("Last-Modified", lastMod)
			_, _ = w.Write(content)
		})

		do := func(method string, headers map[string]string, wantStatus int) {
			t.Helper()

			req, err := http.NewRequest(method, streamPoolURL, nil)
			if err != nil {
				t.Fatal(err)
			}

			for k, v := range headers {
				req.Header.Set(k, v)
			}

			resp, err := h.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}

			_ = mustReadAll(t, resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != wantStatus {
				t.Fatalf("%s %v: status = %d, want %d", method, headers, resp.StatusCode, wantStatus)
			}

			synctest.Wait()
		}

		do(http.MethodGet, nil, http.StatusOK) // the fetch
		do(http.MethodGet, nil, http.StatusOK)
		do(http.MethodHead, nil, http.StatusOK)
		do(http.MethodGet, map[string]string{"If-Modified-Since": lastMod}, http.StatusNotModified)
		do(http.MethodGet, map[string]string{"Range": "bytes=10-19"}, http.StatusPartialContent)

		e := statsEntry(t, rec, streamPoolKey)
		if want := int64(len(content)) + 10; e.Hits != 4 || e.Fetches != 1 || e.BytesSaved != want {
			t.Errorf("hits = %d, fetches = %d, bytes saved = %d; want 4, 1 and %d", e.Hits, e.Fetches, e.BytesSaved, want)
		}
	})
}
