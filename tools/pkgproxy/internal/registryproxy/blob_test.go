// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/idletimeout"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/store"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

var testBlob = strings.Repeat("layer data ", 1000)

// Hosts of blobRegistry's registry and CDN on httptest's in-memory network.
const (
	registryHost = "registry.example"
	cdnHost      = "cdn.example"
)

// blobRegistry is a registry demanding a Bearer token that redirects
// blob downloads to a separate "CDN" host, like Docker Hub does. One
// server on httptest's in-memory network serves both hosts, so a test may
// run it in a synctest bubble.
type blobRegistry struct {
	srv *httptest.Server
	// blob is what the CDN serves for any blob digest.
	blob string
	// blobGets counts blob downloads that reached the CDN.
	blobGets atomic.Int32
	// cdnAuth records an Authorization header seen by the CDN.
	cdnAuth atomic.Value
	// missing makes the registry answer 404 for every blob.
	missing atomic.Bool
	// headCalls counts HEAD requests for blobs at the registry.
	headCalls atomic.Int32
	// hold, if it holds a channel, makes the CDN send the first half of
	// the blob and then wait for the channel to be closed before sending
	// the rest, or for the request to be cancelled.
	hold atomic.Pointer[chan struct{}]
}

func newBlobRegistry(t *testing.T, blob string) *blobRegistry {
	t.Helper()

	b := &blobRegistry{blob: blob}

	cdn := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.blobGets.Add(1)
		b.cdnAuth.Store(r.Header.Get("Authorization"))

		if hold := b.hold.Load(); hold != nil {
			half := len(b.blob) / 2

			w.Header().Set("Content-Length", strconv.Itoa(len(b.blob)))
			_, _ = io.WriteString(w, b.blob[:half])
			_ = http.NewResponseController(w).Flush()

			select {
			case <-*hold:
			case <-r.Context().Done():
				return
			}

			_, _ = io.WriteString(w, b.blob[half:])

			return
		}

		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(b.blob))
	})

	reg := http.NewServeMux()
	reg.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"token":"secret","expires_in":300}`)
	})
	reg.HandleFunc("/v2/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="http://`+registryHost+`/token",service="fake"`)
			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		if !strings.Contains(r.URL.Path, "/blobs/") || b.missing.Load() {
			http.NotFound(w, r)

			return
		}

		if r.Method == http.MethodHead {
			b.headCalls.Add(1)
			w.Header().Set("Content-Length", strconv.Itoa(len(b.blob)))

			return
		}

		http.Redirect(w, r, "http://"+cdnHost+"/blob", http.StatusTemporaryRedirect)
	})

	b.srv = httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == cdnHost {
			cdn.ServeHTTP(w, r)

			return
		}

		reg.ServeHTTP(w, r)
	}))

	return b
}

// handler returns a Handler mirroring the registry, which it reaches over
// the in-memory network.
func (b *blobRegistry) handler(*testing.T) *Handler {
	return &Handler{
		Store:     memstore.New(),
		Upstream:  &url.URL{Scheme: "http", Host: registryHost},
		Transport: b.srv.Client().Transport,
	}
}

func blobPath(name, data string) string {
	return "/v2/" + name + "/blobs/" + digestOf(data)
}

func TestBlobMissIsFetchedVerifiedAndCached(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	h := b.handler(t)
	path := blobPath("library/x", testBlob)

	for i := range 2 {
		rec := get(h, http.MethodGet, path)
		if rec.Code != http.StatusOK || rec.Body.String() != testBlob {
			t.Fatalf("request %d = %d, %d body bytes", i, rec.Code, rec.Body.Len())
		}

		if got := rec.Header().Get("Docker-Content-Digest"); got != digestOf(testBlob) {
			t.Errorf("request %d digest = %q", i, got)
		}

		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(testBlob)) {
			t.Errorf("request %d Content-Length = %q", i, got)
		}
	}

	if got := b.blobGets.Load(); got != 1 {
		t.Errorf("CDN downloads = %d, want 1", got)
	}
}

func TestBlobTokenDoesNotReachTheCDN(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	get(b.handler(t), http.MethodGet, blobPath("library/x", testBlob))

	if got := b.cdnAuth.Load(); got != "" {
		t.Errorf("CDN saw Authorization %q after the redirect", got)
	}
}

func TestBlobRangeOnMissThenHit(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	h := b.handler(t)
	path := blobPath("library/x", testBlob)

	for i := range 2 {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Range", "bytes=10-19")
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusPartialContent || rec.Body.String() != testBlob[10:20] {
			t.Fatalf("request %d = %d %q", i, rec.Code, rec.Body.String())
		}
	}

	if got := b.blobGets.Load(); got != 1 {
		t.Errorf("CDN downloads = %d, want 1", got)
	}
}

func TestBlobHeadMissAsksTheRegistryAndCachesNothing(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	h := b.handler(t)
	path := blobPath("library/x", testBlob)

	rec := get(h, http.MethodHead, path)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Length") != strconv.Itoa(len(testBlob)) || rec.Body.Len() != 0 {
		t.Errorf("HEAD = %d, Content-Length %q, %d body bytes", rec.Code, rec.Header().Get("Content-Length"), rec.Body.Len())
	}

	if b.blobGets.Load() != 0 {
		t.Error("HEAD downloaded the blob")
	}

	get(h, http.MethodGet, path)

	// A HEAD on a cached blob is answered locally.
	before := b.headCalls.Load()
	if rec := get(h, http.MethodHead, path); rec.Code != http.StatusOK || b.headCalls.Load() != before {
		t.Errorf("cached HEAD = %d, upstream HEADs %d -> %d", rec.Code, before, b.headCalls.Load())
	}
}

func TestBlobUnknownIs404(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	b.missing.Store(true)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		if rec := get(b.handler(t), method, blobPath("library/x", testBlob)); rec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", method, rec.Code)
		}
	}
}

func TestBlobWithWrongContentIsNotCached(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	h := b.handler(t)

	srv := httptest.NewServer(h)
	defer srv.Close()

	// Ask for a digest the registry's content does not hash to.
	path := blobPath("library/x", "something else")

	// The body is relayed while it is being verified, but its last byte
	// is held back until the digest checks out, so the client's
	// response is cut short instead of looking like a good download.
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}

	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if err == nil {
		t.Errorf("client read a complete %d-byte body of a blob that failed verification", len(body))
	}

	if _, serr := h.Store.Stat(t.Context(), blobKey(digestOf("something else"))); serr == nil {
		t.Error("corrupt blob was cached")
	}
}

func TestBlobConcurrentMissesShareOneFetch(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	h := b.handler(t)
	path := blobPath("library/x", testBlob)

	var wg sync.WaitGroup

	bodies := make([]string, 8)

	for i := range bodies {
		wg.Add(1)

		go func() {
			defer wg.Done()

			bodies[i] = get(h, http.MethodGet, path).Body.String()
		}()
	}

	wg.Wait()

	for i, body := range bodies {
		if !bytes.Equal([]byte(body), []byte(testBlob)) {
			t.Errorf("client %d got %d bytes, want %d", i, len(body), len(testBlob))
		}
	}

	if got := b.blobGets.Load(); got != 1 {
		t.Errorf("CDN downloads = %d, want 1", got)
	}
}

// failingWriter is a client that goes away once the response has
// started: its first body write fails.
type failingWriter struct {
	*httptest.ResponseRecorder
}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("client went away")
}

func TestBlobFillOutlivesTheClientThatStartedIt(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	hold := make(chan struct{})
	b.hold.Store(&hold)

	h := b.handler(t)
	path := blobPath("library/x", testBlob)

	// The client that starts the fill leaves after the first half of the
	// blob reached pkgproxy.
	h.ServeHTTP(failingWriter{httptest.NewRecorder()}, httptest.NewRequest(http.MethodGet, path, nil))

	// Another client, which joins the fill while the CDN is still
	// sending, gets the whole blob from it.
	done := make(chan *httptest.ResponseRecorder)

	go func() { done <- get(h, http.MethodGet, path) }()

	close(hold)

	if rec := <-done; rec.Code != http.StatusOK || rec.Body.String() != testBlob {
		t.Errorf("second client = %d, %d body bytes", rec.Code, rec.Body.Len())
	}

	if got := b.blobGets.Load(); got != 1 {
		t.Errorf("CDN downloads = %d, want 1", got)
	}

	if _, err := h.Store.Stat(t.Context(), blobKey(digestOf(testBlob))); err != nil {
		t.Errorf("blob not cached: %v", err)
	}
}

// TestBlobStalledFillFailsAndIsRetried: a fill whose CDN goes silent
// partway through fails once the upstream idle timeout passes, instead of
// keeping its download, and every client that joins it, waiting forever
// (gitlab.com/zygoon/pkgproxy#26). Nothing is cached, and the next request
// fetches the blob afresh.
func TestBlobStalledFillFailsAndIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const idle = 30 * time.Second

		b := newBlobRegistry(t, testBlob)
		hold := make(chan struct{})
		b.hold.Store(&hold)

		t.Cleanup(func() { close(hold) })

		h := b.handler(t)
		h.Transport = &idletimeout.Transport{Base: h.Transport, Timeout: idle}

		client := httptest.NewTestServer(t, h).Client()
		blobURL := "http://pkgproxy.example" + blobPath("library/x", testBlob)

		// The CDN sends half the blob and then nothing: the client has
		// its headers and that half, and then its response is cut short
		// once the fill has heard nothing for the idle timeout.
		start := time.Now()

		resp, err := client.Get(blobURL)
		if err != nil {
			t.Fatal(err)
		}

		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("stalled fill = %d, %d body bytes, %v; want 200 cut short", resp.StatusCode, len(body), err)
		}

		if !strings.HasPrefix(testBlob, string(body)) || len(body) < len(testBlob)/2 {
			t.Errorf("client got %d body bytes, want the %d the CDN sent", len(body), len(testBlob)/2)
		}

		if d := time.Since(start); d != idle {
			t.Errorf("stalled fill failed after %v, want %v", d, idle)
		}

		synctest.Wait()

		if _, err := h.Store.Stat(t.Context(), blobKey(digestOf(testBlob))); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("stalled blob is cached: %v", err)
		}

		// The CDN recovers, and the failed fill is gone: the next request
		// fetches the blob afresh, and it is cached.
		b.hold.Store(nil)

		resp, err = client.Get(blobURL)
		if err != nil {
			t.Fatal(err)
		}

		body, err = io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		if err != nil || resp.StatusCode != http.StatusOK || string(body) != testBlob {
			t.Fatalf("retry = %d, %d body bytes, %v", resp.StatusCode, len(body), err)
		}

		if got := b.blobGets.Load(); got != 2 {
			t.Errorf("CDN downloads = %d, want 2", got)
		}

		synctest.Wait()

		if _, err := h.Store.Stat(t.Context(), blobKey(digestOf(testBlob))); err != nil {
			t.Errorf("blob not cached after the retry: %v", err)
		}
	})
}

func TestBlobServesAreRecordedInStats(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	h := b.handler(t)

	rec, err := stats.Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatal(err)
	}

	h.Stats = rec
	path := blobPath("library/x", testBlob)

	get(h, http.MethodHead, path) // not counted: answered by the registry
	get(h, http.MethodGet, path)  // streamed miss: a fetch
	get(h, http.MethodGet, path)  // a hit, saving the whole blob
	get(h, http.MethodHead, path) // a hit, saving nothing

	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Range", "bytes=10-19")
	h.ServeHTTP(httptest.NewRecorder(), req) // a hit, saving the range

	size := int64(len(testBlob))
	want := stats.Entry{
		Type: stats.TypeDocker, Key: "library/x@" + digestOf(testBlob), Content: true,
		SizeBytes: size, Hits: 3, Fetches: 1, BytesSaved: size + 10,
	}

	if got := rec.TopByBytesSaved(0); len(got) != 1 || got[0] != want {
		t.Errorf("stats = %+v, want [%+v]", got, want)
	}
}

func TestBlobRangeMissIsRecordedAsFetch(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	h := b.handler(t)

	rec, err := stats.Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatal(err)
	}

	h.Stats = rec

	req := httptest.NewRequest(http.MethodGet, blobPath("library/x", testBlob), nil)
	req.Header.Set("Range", "bytes=10-19")
	h.ServeHTTP(httptest.NewRecorder(), req)
	get(h, http.MethodGet, blobPath("library/x", testBlob))

	if got := rec.TopByBytesSaved(0); len(got) != 1 || got[0].Hits != 1 || got[0].Fetches != 1 {
		t.Errorf("stats = %+v, want one entry with 1 hit and 1 fetch", got)
	}
}
