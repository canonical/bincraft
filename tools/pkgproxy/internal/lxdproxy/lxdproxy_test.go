// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package lxdproxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/lxdindex"
	"gitlab.com/zygoon/pkgproxy/internal/simplestreams"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// testHarness wires a Handler to a fake upstream simplestreams mirror,
// mirroring internal/gomodproxy's testHarness shape. The upstream lives on
// httptest's in-memory network, so a harness made inside a synctest bubble
// runs entirely in it.
type testHarness struct {
	t        *testing.T
	mux      *http.ServeMux
	upstream *httptest.Server
	handler  *Handler
	store    *memstore.Store
	lookup   *lxdindex.Store
	hits     atomic.Int64
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()

	h := &testHarness{t: t, mux: http.NewServeMux()}
	h.upstream = httptest.NewTestServer(t, h.mux)

	h.store = memstore.New()
	h.lookup = lxdindex.NewStore()
	h.handler = &Handler{
		Store:     h.store,
		Remotes:   map[string]*url.URL{"images": {Scheme: "http", Host: "upstream.example"}},
		BasePath:  "/lxd",
		Lookup:    h.lookup,
		Transport: h.upstream.Client().Transport,
	}

	return h
}

// handleCounting registers a handler at pattern on the fake upstream mux,
// counting how many times the upstream was actually contacted.
func (h *testHarness) handleCounting(pattern string, fn http.HandlerFunc) {
	h.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		h.hits.Add(1)
		fn(w, r)
	})
}

func (h *testHarness) do(method, path string, headers map[string]string) *httptest.ResponseRecorder {
	h.t.Helper()

	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)

	return rec
}

func TestServeHTTP_MethodNotAllowed(t *testing.T) {
	h := newTestHarness(t)

	rec := h.do(http.MethodPost, "/lxd/images/streams/v1/index.json", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestServeHTTP_UnknownRemote404(t *testing.T) {
	h := newTestHarness(t)

	rec := h.do(http.MethodGet, "/lxd/unknown/streams/v1/index.json", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestServeHTTP_NoRemoteNamed404(t *testing.T) {
	h := newTestHarness(t)

	for _, p := range []string{"/lxd", "/lxd/", "/lxd/images", "/lxd/images/"} {
		rec := h.do(http.MethodGet, p, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want %d", p, rec.Code, http.StatusNotFound)
		}
	}
}

func TestServeHTTP_PathTraversal400(t *testing.T) {
	h := newTestHarness(t)

	// httptest.NewRequest doesn't clean ".." out of the path the way a
	// real client/ServeMux redirect might, so this actually reaches
	// Handler.ServeHTTP with the raw traversal attempt intact.
	req := httptest.NewRequest(http.MethodGet, "/lxd/images/../../etc/passwd", nil)
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

const testIndexDoc = `{"format":"index:1.0","index":{"images.example:images":{"path":"streams/v1/images.json","format":"products:1.0"}}}`

func testProductDoc(hash string) string {
	return fmt.Sprintf(`{"format":"products:1.0","content_id":"images.example:images","products":{"p":{"versions":{"v1":{"items":{"root.squashfs":{"path":"images/p/v1/rootfs.squashfs","sha256":"%s","size":5,"ftype":"root.squashfs"}}}}}}}`, hash)
}

func TestServeIndex_MissThenHit(t *testing.T) {
	h := newTestHarness(t)
	h.handleCounting("GET /streams/v1/index.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(testIndexDoc))
	})

	rec := h.do(http.MethodGet, "/lxd/images/streams/v1/index.json", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != testIndexDoc {
		t.Fatalf("miss: status=%d body=%q", rec.Code, rec.Body.String())
	}

	if got := h.hits.Load(); got != 1 {
		t.Fatalf("upstream hits after miss = %d, want 1", got)
	}

	rec = h.do(http.MethodGet, "/lxd/images/streams/v1/index.json", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != testIndexDoc {
		t.Fatalf("hit: status=%d body=%q", rec.Code, rec.Body.String())
	}

	if got := h.hits.Load(); got != 1 {
		t.Fatalf("upstream hits after cache hit = %d, want still 1", got)
	}
}

func TestServeIndex_StaleServedOnUpstreamFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		var fail atomic.Bool

		h.handleCounting("GET /streams/v1/index.json", func(w http.ResponseWriter, r *http.Request) {
			if fail.Load() {
				w.WriteHeader(http.StatusInternalServerError)

				return
			}

			_, _ = w.Write([]byte(testIndexDoc))
		})

		h.handler.RevalidateTTL = time.Minute

		rec := h.do(http.MethodGet, "/lxd/images/streams/v1/index.json", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("initial fetch: status=%d", rec.Code)
		}

		time.Sleep(time.Minute + time.Second) // let the TTL elapse
		fail.Store(true)

		rec = h.do(http.MethodGet, "/lxd/images/streams/v1/index.json", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != testIndexDoc {
			t.Errorf("stale-serve: status=%d body=%q, want 200 with the last-known body", rec.Code, rec.Body.String())
		}
	})
}

func TestServeProduct_LearnsBlobHashesForServeBlob(t *testing.T) {
	h := newTestHarness(t)

	h.handleCounting("GET /streams/v1/images.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(testProductDoc(sha256Hex("hello"))))
	})
	h.handleCounting("GET /images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello"))
	})

	// Before the product catalog has been fetched, the blob path is
	// unknown — strict allowlist, refused outright.
	rec := h.do(http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("blob before product fetch: status=%d, want 404", rec.Code)
	}

	rec = h.do(http.MethodGet, "/lxd/images/streams/v1/images.json", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("product fetch: status=%d", rec.Code)
	}

	rec = h.do(http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello" {
		t.Fatalf("blob after product fetch: status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestServeProduct_ParseFailureCachesRawBytes(t *testing.T) {
	h := newTestHarness(t)

	const garbage = "not valid json"

	h.handleCounting("GET /streams/v1/images.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(garbage))
	})

	rec := h.do(http.MethodGet, "/lxd/images/streams/v1/images.json", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != garbage {
		t.Fatalf("status=%d body=%q, want 200 with the raw unparseable body relayed", rec.Code, rec.Body.String())
	}

	// Served again from cache, without hitting upstream a second time.
	rec = h.do(http.MethodGet, "/lxd/images/streams/v1/images.json", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != garbage {
		t.Fatalf("cached: status=%d body=%q", rec.Code, rec.Body.String())
	}

	if got := h.hits.Load(); got != 1 {
		t.Fatalf("upstream hits = %d, want 1", got)
	}
}

func TestServeBlob_UnknownPathNeverFetchesUpstream(t *testing.T) {
	h := newTestHarness(t)

	h.handleCounting("GET /images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello"))
	})

	rec := h.do(http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}

	if got := h.hits.Load(); got != 0 {
		t.Fatalf("upstream hits = %d, want 0 (never fetched)", got)
	}
}

func TestServeBlob_MissThenHit(t *testing.T) {
	h := newTestHarness(t)

	h.seedBlobHash("images/p/v1/rootfs.squashfs", sha256Hex("hello"), 5)

	h.handleCounting("GET /images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello"))
	})

	rec := h.do(http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello" {
		t.Fatalf("miss: status=%d body=%q", rec.Code, rec.Body.String())
	}

	rec = h.do(http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello" {
		t.Fatalf("hit: status=%d body=%q", rec.Code, rec.Body.String())
	}

	if got := h.hits.Load(); got != 1 {
		t.Fatalf("upstream hits = %d, want 1", got)
	}
}

func TestServeBlob_HashMismatchNotCached(t *testing.T) {
	h := newTestHarness(t)

	h.seedBlobHash("images/p/v1/rootfs.squashfs", strings.Repeat("f", 64), 5)

	h.handleCounting("GET /images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello"))
	})

	rec := h.do(http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", nil)
	// The leader streams the (invalid) bytes through regardless — see
	// serveBlobStreaming's doc comment — but must not have cached them.
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	if _, err := h.store.Stat(t.Context(), "images/images/p/v1/rootfs.squashfs"); err == nil {
		t.Fatal("blob was cached despite a hash mismatch")
	}
}

func TestServeBlob_RangeOnHit(t *testing.T) {
	h := newTestHarness(t)

	h.seedBlobHash("images/p/v1/rootfs.squashfs", sha256Hex("hello world"), 11)

	h.handleCounting("GET /images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello world"))
	})

	// Prime the cache.
	if rec := h.do(http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", nil); rec.Code != http.StatusOK {
		t.Fatalf("priming fetch: status=%d", rec.Code)
	}

	rec := h.do(http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", map[string]string{"Range": "bytes=6-10"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "world" {
		t.Fatalf("range-on-hit: status=%d body=%q, want 206 %q", rec.Code, rec.Body.String(), "world")
	}
}

// TestServeBlob_IfRange: a resume carries the Last-Modified the client saw;
// it is only honoured while it still names the cached entry.
func TestServeBlob_IfRange(t *testing.T) {
	h := newTestHarness(t)

	h.seedBlobHash("images/p/v1/rootfs.squashfs", sha256Hex("hello world"), 11)

	h.handleCounting("GET /images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello world"))
	})

	const path = "/lxd/images/images/p/v1/rootfs.squashfs"

	// The first GET is a streamed miss (no Last-Modified); the second is
	// served from the store, which is what a resuming client sees.
	h.do(http.MethodGet, path, nil)

	rec := h.do(http.MethodGet, path, nil)

	lastMod := rec.Header().Get("Last-Modified")
	if lastMod == "" {
		t.Fatal("cached response has no Last-Modified to resume against")
	}

	rec = h.do(http.MethodGet, path, map[string]string{"Range": "bytes=6-10", "If-Range": lastMod})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "world" {
		t.Fatalf("matching If-Range: status=%d body=%q, want 206 %q", rec.Code, rec.Body.String(), "world")
	}

	rec = h.do(http.MethodGet, path, map[string]string{"Range": "bytes=6-10", "If-Range": "Thu, 01 Jan 1970 00:00:00 GMT"})
	if rec.Code != http.StatusOK || rec.Body.String() != "hello world" {
		t.Fatalf("stale If-Range: status=%d body=%q, want 200 %q", rec.Code, rec.Body.String(), "hello world")
	}
}

func TestServeBlob_RangeOnMissBuffered(t *testing.T) {
	h := newTestHarness(t)

	h.seedBlobHash("images/p/v1/rootfs.squashfs", sha256Hex("hello world"), 11)

	h.handleCounting("GET /images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello world"))
	})

	rec := h.do(http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", map[string]string{"Range": "bytes=6-10"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "world" {
		t.Fatalf("range-on-miss: status=%d body=%q, want 206 %q", rec.Code, rec.Body.String(), "world")
	}

	// Now cached in full, a plain GET serves from the store.
	rec = h.do(http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello world" {
		t.Fatalf("follow-up full GET: status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestServeBlob_ConcurrentMissesDedupeToOneUpstreamFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		const payload = "hello world, this is a concurrently-fetched blob"

		h.seedBlobHash("images/p/v1/rootfs.squashfs", sha256Hex(payload), int64(len(payload)))

		started := make(chan struct{})
		release := make(chan struct{})

		h.handleCounting("GET /images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-release

			_, _ = w.Write([]byte(payload))
		})

		client := httptest.NewTestServer(t, h.handler).Client()

		const n = 5

		results := make(chan string, n)

		for range n {
			go func() {
				resp, err := client.Get("http://pkgproxy.example/lxd/images/images/p/v1/rootfs.squashfs")
				if err != nil {
					results <- "error: " + err.Error()

					return
				}

				defer func() { _ = resp.Body.Close() }()

				body, _ := io.ReadAll(resp.Body)
				results <- string(body)
			}()
		}

		<-started
		// Let the other requests join the shared fill before
		// the fetch completes.
		synctest.Wait()
		close(release)

		for range n {
			if got := <-results; got != payload {
				t.Errorf("concurrent fetch returned %q, want %q", got, payload)
			}
		}

		if got := h.hits.Load(); got != 1 {
			t.Errorf("upstream hits = %d, want 1 (singleflight-deduped)", got)
		}
	})
}

// seedBlobHash records path's expected hash directly in the harness's
// Lookup, simulating a product catalog having already been parsed —
// tests that only care about blob-serving behavior don't need to spin up
// a whole product-catalog fetch first.
func (h *testHarness) seedBlobHash(path, sha256Hex string, size int64) {
	h.lookup.UpdateProduct("images", []simplestreams.FileEntry{{Path: path, SHA256: sha256Hex, Size: size}})
}

// sha256Hex returns the lowercase hex SHA256 of s, for building test
// fixtures whose "expected hash" must match content this test also
// serves from the fake upstream.
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// TestServeBlob_SharedFetchOutlivesLeader: the client whose request
// started a streamed fetch hangs up halfway through the body; another
// client already waiting on the same fetch still gets the whole blob, and
// it is cached (gitlab.com/zygoon/pkgproxy#32).
func TestServeBlob_SharedFetchOutlivesLeader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		payload := strings.Repeat("0123456789abcdef", 1<<12)
		half := len(payload) / 2

		h.seedBlobHash("images/p/v1/rootfs.squashfs", sha256Hex(payload), int64(len(payload)))

		halfway := make(chan struct{})
		release := make(chan struct{})

		h.handleCounting("GET /images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(payload[:half]))
			_ = http.NewResponseController(w).Flush()

			close(halfway)
			<-release

			_, _ = w.Write([]byte(payload[half:]))
		})

		client := httptest.NewTestServer(t, h.handler).Client()

		const blobURL = "http://pkgproxy.example/lxd/images/images/p/v1/rootfs.squashfs"

		ctx, cancel := context.WithCancel(t.Context())

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, blobURL, nil)
		if err != nil {
			t.Fatal(err)
		}

		go func() {
			if resp, err := client.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}()

		<-halfway

		waiter := make(chan string, 1)

		go func() {
			resp, err := client.Get(blobURL)
			if err != nil {
				waiter <- "error: " + err.Error()

				return
			}

			defer func() { _ = resp.Body.Close() }()

			body, err := io.ReadAll(resp.Body)
			if err != nil {
				waiter <- "error: " + err.Error()

				return
			}

			waiter <- string(body)
		}()

		// Let the waiter join the fetch, then hang up the leader and let the
		// proxy notice before the rest of the body arrives.
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(release)

		if got := <-waiter; got != payload {
			t.Errorf("waiter got %d bytes (%.40q), want the whole %d-byte blob", len(got), got, len(payload))
		}

		if _, err := h.store.Stat(t.Context(), "images/images/p/v1/rootfs.squashfs"); err != nil {
			t.Errorf("blob not cached after its leader hung up: %v", err)
		}

		if got := h.hits.Load(); got != 1 {
			t.Errorf("upstream hits = %d, want 1 (shared)", got)
		}
	})
}

// TestServeIndex_StaleServedWhenUpstreamStalls: a revalidation that does
// not finish within RevalidateWait is answered from the stale entry, and
// the other metadata the same upstream serves is then answered from the
// cache without asking it again (gitlab.com/zygoon/pkgproxy#37).
func TestServeIndex_StaleServedWhenUpstreamStalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		var stalling atomic.Bool

		unblock := make(chan struct{})
		// Runs before the harness closes its servers.
		t.Cleanup(func() { close(unblock) })

		product := testProductDoc(sha256Hex("hello"))
		bodies := map[string]string{"/streams/v1/index.json": testIndexDoc, "/streams/v1/images.json": product}

		for p, body := range bodies {
			h.handleCounting("GET "+p, func(w http.ResponseWriter, r *http.Request) {
				if stalling.Load() {
					select {
					case <-unblock:
					case <-r.Context().Done():
					}

					return
				}

				_, _ = w.Write([]byte(body))
			})
		}

		h.handler.RevalidateTTL = time.Minute
		h.handler.RevalidateWait = 5 * time.Second
		h.handler.UpstreamRetryInterval = time.Hour

		for p := range bodies {
			if rec := h.do(http.MethodGet, "/lxd/images"+p, nil); rec.Code != http.StatusOK {
				t.Fatalf("first GET %s: status=%d", p, rec.Code)
			}
		}

		time.Sleep(time.Minute + time.Second) // let the TTL elapse
		stalling.Store(true)

		start := time.Now()

		rec := h.do(http.MethodGet, "/lxd/images/streams/v1/index.json", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != testIndexDoc {
			t.Errorf("stalled revalidation: status=%d body=%q, want the stale index", rec.Code, rec.Body.String())
		}

		if d := time.Since(start); d != h.handler.RevalidateWait {
			t.Errorf("stalled revalidation took %v, want RevalidateWait (%v)", d, h.handler.RevalidateWait)
		}

		rec = h.do(http.MethodGet, "/lxd/images/streams/v1/images.json", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != product {
			t.Errorf("upstream failing: status=%d, want the stale catalog", rec.Code)
		}

		// Two first fetches and the stalled revalidation of the index.
		if n := h.hits.Load(); n != 3 {
			t.Errorf("upstream hits = %d, want 3 (a failing upstream is not asked again)", n)
		}
	})
}
