// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/idletimeout"
	"gitlab.com/zygoon/pkgproxy/internal/origin"
)

// These tests pin the behaviour behind gitlab.com/zygoon/pkgproxy#24: a
// cache miss on a large pool/** blob must start answering as soon as the
// origin does, instead of staying silent until the whole file is
// downloaded (clients give up on a silent connection after ~30s), and the
// download must survive the client that triggered it giving up.
//
// They run in synctest bubbles: a test that deadlocks fails at once, and
// streamTimeout passes only once everything in it is stuck.

const (
	streamPoolURL = "http://deb.debian.org/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb"
	streamPoolKey = "deb.debian.org/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb"
	streamTimeout = 10 * time.Second
)

// gatedOrigin serves content at the pool path in two phases: the headers
// and the first `head` bytes immediately, the rest only once gate is
// closed. With head == 0 the response headers alone are sent up front.
func gatedOrigin(h *testHarness, content []byte, head int, gate <-chan struct{}) {
	h.handleCounting("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		w.Header().Set("Last-Modified", time.Unix(1700000000, 0).UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)

		if head > 0 {
			_, _ = w.Write(content[:head])
		}

		w.(http.Flusher).Flush()

		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}

		_, _ = w.Write(content[head:])
	})
}

func testContent(n int) []byte {
	return bytes.Repeat([]byte("0123456789abcdef"), n/16)
}

func (h *testHarness) request(t *testing.T, ctx context.Context, headers map[string]string) (*http.Response, error) {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, streamPoolURL, nil)
	if err != nil {
		t.Fatal(err)
	}

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	return h.client.Do(req)
}

// waitCached waits for the proxy to settle and expects the object to be
// cached by then. The caller runs in a synctest bubble.
func (h *testHarness) waitCached(t *testing.T, size int) {
	t.Helper()

	synctest.Wait()

	meta, err := h.handler.Store.Stat(t.Context(), streamPoolKey)
	if err != nil {
		t.Fatalf("object never got cached: %v", err)
	}

	if meta.Size != int64(size) {
		t.Fatalf("cached size = %d, want %d", meta.Size, size)
	}
}

// TestPoolStream_HeadersBeforeOriginBody: the client has its response
// headers while the origin is still sending nothing, and the body then
// arrives as the origin produces it.
func TestPoolStream_HeadersBeforeOriginBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		content := testContent(64 * 1024)
		gate := make(chan struct{})

		gatedOrigin(h, content, 0, gate)

		ctx, cancel := context.WithTimeout(t.Context(), streamTimeout)
		defer cancel()

		resp, err := h.request(t, ctx, nil)
		if err != nil {
			t.Fatalf("no response while the origin was still holding back its body: %v", err)
		}

		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusOK || resp.ContentLength != int64(len(content)) {
			t.Fatalf("status = %d, length = %d, want 200 and %d", resp.StatusCode, resp.ContentLength, len(content))
		}

		close(gate)

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(body, content) {
			t.Fatal("body differs from the origin's")
		}

		h.waitCached(t, len(content))

		// A second request is a plain cache hit.
		resp2, err := h.request(t, ctx, nil)
		if err != nil {
			t.Fatal(err)
		}

		body2 := mustReadAll(t, resp2.Body)
		_ = resp2.Body.Close()

		if !bytes.Equal(body2, content) {
			t.Fatal("cache hit body differs")
		}

		if got := h.hitCount("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb"); got != 1 {
			t.Fatalf("origin hit count = %d, want 1", got)
		}
	})
}

// TestPoolStream_ClientDisconnectStillCaches: the client that triggered the
// fetch hangs up part-way (the production failure); the download carries on
// and its retry is served from the cache with no second origin fetch.
func TestPoolStream_ClientDisconnectStillCaches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		content := testContent(64 * 1024)
		gate := make(chan struct{})

		gatedOrigin(h, content, 4096, gate)

		ctx, cancel := context.WithCancel(t.Context())

		resp, err := h.request(t, ctx, nil)
		if err != nil {
			t.Fatal(err)
		}

		first := make([]byte, 4096)
		if _, err := io.ReadFull(resp.Body, first); err != nil {
			t.Fatal(err)
		}

		// Give up while the origin is still mid-download.
		cancel()

		_ = resp.Body.Close()

		// The proxy's fetch must not be tied to that client: let the origin
		// finish and expect the object to land in the cache regardless.
		close(gate)
		h.waitCached(t, len(content))

		ctx2, cancel2 := context.WithTimeout(t.Context(), streamTimeout)
		defer cancel2()

		resp2, err := h.request(t, ctx2, nil)
		if err != nil {
			t.Fatal(err)
		}

		body := mustReadAll(t, resp2.Body)
		_ = resp2.Body.Close()

		if !bytes.Equal(body, content) {
			t.Fatal("retry body differs from the origin's")
		}

		if got := h.hitCount("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb"); got != 1 {
			t.Fatalf("origin hit count = %d, want 1 (the retry must not refetch)", got)
		}
	})
}

// TestPoolStream_ConcurrentClientsShareOneFetch: a client arriving while a
// fill is under way tails it too, rather than waiting for it to finish or
// starting a second origin fetch.
func TestPoolStream_ConcurrentClientsShareOneFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		content := testContent(256 * 1024)
		gate := make(chan struct{})

		gatedOrigin(h, content, 8192, gate)

		ctx, cancel := context.WithTimeout(t.Context(), streamTimeout)
		defer cancel()

		first, err := h.request(t, ctx, nil)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = first.Body.Close() }()

		// The second client joins with the first one mid-way through.
		second, err := h.request(t, ctx, nil)
		if err != nil {
			t.Fatalf("a client joining an in-progress fill got no response: %v", err)
		}

		defer func() { _ = second.Body.Close() }()

		close(gate)

		for i, resp := range []*http.Response{first, second} {
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("client %d: %v", i, err)
			}

			if !bytes.Equal(body, content) {
				t.Fatalf("client %d: body differs from the origin's", i)
			}
		}

		if got := h.hitCount("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb"); got != 1 {
			t.Fatalf("origin hit count = %d, want 1", got)
		}
	})
}

// TestPoolStream_RangeResumeDuringFill: apt resuming a partial download
// (Range + If-Range) while the object is still being fetched gets the tail
// of it as a 206, without waiting for the fetch to complete.
func TestPoolStream_RangeResumeDuringFill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		content := testContent(64 * 1024)
		gate := make(chan struct{})

		gatedOrigin(h, content, 1024, gate)

		ctx, cancel := context.WithTimeout(t.Context(), streamTimeout)
		defer cancel()

		// Start the fill and learn the validators, as the interrupted first
		// attempt would have.
		first, err := h.request(t, ctx, nil)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = first.Body.Close() }()

		lastModified := first.Header.Get("Last-Modified")
		if lastModified == "" {
			t.Fatal("no Last-Modified to resume against")
		}

		const from = 1000

		resp, err := h.request(t, ctx, map[string]string{
			"Range":    fmt.Sprintf("bytes=%d-", from),
			"If-Range": lastModified,
		})
		if err != nil {
			t.Fatalf("resume during fill got no response: %v", err)
		}

		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusPartialContent {
			t.Fatalf("status = %d, want 206", resp.StatusCode)
		}

		if want := fmt.Sprintf("bytes %d-%d/%d", from, len(content)-1, len(content)); resp.Header.Get("Content-Range") != want {
			t.Fatalf("Content-Range = %q, want %q", resp.Header.Get("Content-Range"), want)
		}

		close(gate)

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(body, content[from:]) {
			t.Fatal("resumed body differs from the tail of the origin's")
		}
	})
}

// TestPoolStream_OriginFailsMidBody: an origin that dies part-way must not
// leave a truncated object cached, and must not look like a complete
// download to the client; a later request fetches afresh.
func TestPoolStream_OriginFailsMidBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		content := testContent(64 * 1024)

		var attempts int

		h.mux.HandleFunc("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, _ *http.Request) {
			attempts++

			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.WriteHeader(http.StatusOK)

			if attempts == 1 {
				_, _ = w.Write(content[:4096])
				w.(http.Flusher).Flush()
				// Returning with less than Content-Length makes net/http
				// drop the connection, which the proxy sees as a short body.
				return
			}

			_, _ = w.Write(content)
		})

		ctx, cancel := context.WithTimeout(t.Context(), streamTimeout)
		defer cancel()

		resp, err := h.request(t, ctx, nil)
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}

		if err == nil {
			t.Fatal("client saw a clean end of a body the origin never finished sending")
		}

		if _, err := h.handler.Store.Stat(ctx, streamPoolKey); err == nil {
			t.Fatal("truncated object was cached")
		}

		resp, err = h.request(t, ctx, nil)
		if err != nil {
			t.Fatal(err)
		}

		body := mustReadAll(t, resp.Body)
		_ = resp.Body.Close()

		if !bytes.Equal(body, content) {
			t.Fatal("retry did not get the full object")
		}
	})
}

// TestFillDrainTimeout: the handler's FillDrainTimeout defaults sensibly
// (the drain itself is internal/fill's).
func TestFillDrainTimeout(t *testing.T) {
	t.Run("handler honours its setting", func(t *testing.T) {
		h := &Handler{}
		if h.fillDrainTimeout() != DefaultFillDrainTimeout {
			t.Fatal("zero value must mean the default")
		}

		h.FillDrainTimeout = time.Second
		if h.fillDrainTimeout() != time.Second {
			t.Fatal("explicit value ignored")
		}
	})
}

// TestPoolStream_MismatchFallbackStreams: a fill that cannot be tailed
// (the origin sends no Content-Length) and then fails verification is
// answered from the origin as a stream, not buffered in full first
// (gitlab.com/zygoon/pkgproxy#34). The fallback origin response stalls
// halfway until the client has read that half, which only a streamed
// fallback lets it do.
func TestPoolStream_MismatchFallbackStreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		content := testContent(1 << 16)
		half := len(content) / 2

		packagesBody := syntheticPackagesFixture("pool/main/x/xtest/xtest_1.0-1_amd64.deb", []byte("what the index promised"))

		h.handleCounting("/debian/dists/bookworm/main/binary-amd64/Packages", func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "Packages", time.Now(), bytes.NewReader(packagesBody))
		})

		resp := h.get(t, "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages", nil)
		_ = resp.Body.Close()

		gate := make(chan struct{})

		var calls atomic.Int32

		h.handleCounting("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
			// Flushing before the body is complete makes the response
			// chunked, with no Content-Length.
			_, _ = w.Write(content[:half])
			w.(http.Flusher).Flush()

			if calls.Add(1) > 1 {
				select {
				case <-gate:
				case <-r.Context().Done():
					return
				}
			}

			_, _ = w.Write(content[half:])
		})

		// Both the response headers and the first half of the body must
		// arrive while the origin is still holding back the rest.
		type result struct {
			resp  *http.Response
			first []byte
			err   error
		}

		readHalf := make(chan result, 1)

		go func() {
			resp, err := h.request(t, t.Context(), nil)
			if err != nil {
				readHalf <- result{err: err}

				return
			}

			first := make([]byte, half)
			_, err = io.ReadFull(resp.Body, first)
			readHalf <- result{resp, first, err}
		}()

		var res result

		select {
		case res = <-readHalf:
		case <-time.After(streamTimeout):
			close(gate)

			if res := <-readHalf; res.resp != nil {
				_ = res.resp.Body.Close()
			}

			t.Fatal("no body before the fallback fetch completed — it is buffered, not streamed")
		}

		if res.err != nil {
			t.Fatal(res.err)
		}

		resp = res.resp

		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}

		first := res.first

		close(gate)

		rest, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}

		if got := append(first, rest...); !bytes.Equal(got, content) {
			t.Errorf("client got %d bytes, want the origin's %d unmodified", len(got), len(content))
		}

		if _, err := h.handler.Store.Stat(t.Context(), streamPoolKey); err == nil {
			t.Error("mismatched content got cached")
		}
	})
}

// TestPoolStream_StalledOriginIsRetried: an origin that goes silent
// mid-body fails its fill once the upstream idle timeout expires, instead
// of keeping the fill — and every request that joins it — open forever;
// the next request starts a fresh fill (gitlab.com/zygoon/pkgproxy#26).
func TestPoolStream_StalledOriginIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		content := testContent(64 * 1024)

		base := h.handler.Origin.(*origin.HTTPFetcher).Client.Transport
		h.handler.Origin = origin.NewHTTPFetcher(&http.Client{
			Transport: &idletimeout.Transport{Base: base, Timeout: 100 * time.Millisecond},
		})

		release := make(chan struct{})

		t.Cleanup(func() { close(release) })

		var attempts atomic.Int32

		h.mux.HandleFunc("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.WriteHeader(http.StatusOK)

			if attempts.Add(1) == 1 {
				_, _ = w.Write(content[:4096])
				w.(http.Flusher).Flush()

				select {
				case <-release:
				case <-r.Context().Done():
				}

				return
			}

			_, _ = w.Write(content)
		})

		ctx, cancel := context.WithTimeout(t.Context(), streamTimeout)
		defer cancel()

		resp, err := h.request(t, ctx, nil)
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}

		if err == nil {
			t.Fatal("client saw a clean end of a body the origin never finished sending")
		}

		if ctx.Err() != nil {
			t.Fatal("the stalled fill was never given up on")
		}

		resp, err = h.request(t, ctx, nil)
		if err != nil {
			t.Fatal(err)
		}

		body := mustReadAll(t, resp.Body)
		_ = resp.Body.Close()

		if !bytes.Equal(body, content) {
			t.Fatal("retry did not get the full object")
		}

		h.waitCached(t, len(content))

		if got := attempts.Load(); got != 2 {
			t.Errorf("origin attempts = %d, want 2", got)
		}
	})
}
