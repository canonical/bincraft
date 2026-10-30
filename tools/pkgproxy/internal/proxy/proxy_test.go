// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/apt"
	"gitlab.com/zygoon/pkgproxy/internal/cachekey"
	"gitlab.com/zygoon/pkgproxy/internal/index"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/origin"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// testHarness wires a Handler up to two httptest servers the way a real
// deployment wires a proxy between apt and a mirror. Both live on
// httptest's in-memory network, so a harness made inside a synctest
// bubble runs entirely in it:
//
//   - originSrv is the fake upstream archive. Its client sends every
//     request there, whatever host it names (e.g. "deb.debian.org") —
//     the same trick real forward proxies need DNS/routing for, without
//     needing either here.
//   - proxySrv wraps the Handler under test.
//   - client is what a test dials calls through: an *http.Client
//     configured with Acquire::http::Proxy-equivalent behavior
//     (Transport.Proxy), issuing real absolute-URI requests exactly like
//     apt would.
type testHarness struct {
	t         *testing.T
	mux       *http.ServeMux
	originSrv *httptest.Server
	proxySrv  *httptest.Server
	client    *http.Client
	handler   *Handler
	hits      map[string]*int64 // path -> request count, for cache-hit assertions
	hitsMu    sync.Mutex
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	h := &testHarness{t: t, mux: http.NewServeMux(), hits: map[string]*int64{}}
	h.originSrv = httptest.NewTestServer(t, h.mux)

	h.handler = &Handler{
		Resolver: cachekey.PathResolver{},
		Store:    memstore.New(),
		Origin:   origin.NewHTTPFetcher(h.originSrv.Client()),
		Index:    index.NewStore(),
	}
	h.proxySrv = httptest.NewTestServer(t, h.handler)

	tr := h.proxySrv.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyURL(mustParseURL(t, "http://pkgproxy.example"))
	h.client = &http.Client{Transport: tr}

	return h
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()

	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}

	return u
}

// handleCounting registers a handler at pattern that increments a hit
// counter before delegating to fn, so tests can assert how many times the
// origin was actually contacted for a given path.
func (h *testHarness) handleCounting(pattern string, fn http.HandlerFunc) {
	h.hitsMu.Lock()
	counter := new(int64)
	h.hits[pattern] = counter
	h.hitsMu.Unlock()
	h.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(counter, 1)
		fn(w, r)
	})
}

func (h *testHarness) hitCount(pattern string) int64 {
	h.hitsMu.Lock()
	defer h.hitsMu.Unlock()

	c, ok := h.hits[pattern]
	if !ok {
		return 0
	}

	return atomic.LoadInt64(c)
}

// get issues a client request through the proxy for an absolute debian.org
// (or similar) URL, the way apt would with Acquire::http::Proxy set.
func (h *testHarness) get(t *testing.T, rawURL string, headers map[string]string) *http.Response {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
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

	return resp
}

func mustReadAll(t *testing.T, r io.Reader) []byte {
	t.Helper()

	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}

	return b
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// syntheticPackagesFixture builds a Packages-file stanza in the real
// Debian format (docs/design/apt.md §2.4, matching the shape seen in
// testdata/apt/debian/packages-snippet.txt) for a small, made-up package
// whose content and hash are generated here rather than downloaded, since
// real pool .deb files are tens of MB.
func syntheticPackagesFixture(filename string, content []byte) []byte {
	sum := sha256Hex(content)
	stanza := fmt.Sprintf(`Package: xtest
Version: 1.0-1
Architecture: amd64
Maintainer: Test <test@example.org>
Filename: %s
Size: %d
MD5sum: %s
SHA256: %s
Description: synthetic test fixture package
`, filename, len(content), strings.Repeat("0", 32), sum)

	return []byte(stanza)
}

func TestPoolFile_CacheMissThenHit(t *testing.T) {
	h := newTestHarness(t)

	poolContent := []byte("synthetic .deb content for xtest_1.0-1_amd64.deb")
	packagesBody := syntheticPackagesFixture("pool/main/x/xtest/xtest_1.0-1_amd64.deb", poolContent)

	h.handleCounting("/debian/dists/bookworm/main/binary-amd64/Packages", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Packages", time.Now(), bytes.NewReader(packagesBody))
	})
	h.handleCounting("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "xtest.deb", time.Now(), bytes.NewReader(poolContent))
	})

	// apt update: fetch the Packages index first, which populates the
	// hash the pool fetch will be verified against.
	resp := h.get(t, "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Packages fetch: status = %d", resp.StatusCode)
	}

	_ = resp.Body.Close()

	// apt install: fetch the pool file. Cache miss -> verified against
	// the hash learned above -> cached.
	resp = h.get(t, "http://deb.debian.org/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pool fetch: status = %d", resp.StatusCode)
	}

	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body) != string(poolContent) {
		t.Fatalf("body = %q, want %q", body, poolContent)
	}

	if h.hitCount("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb") != 1 {
		t.Fatalf("expected exactly one origin hit for the pool file so far")
	}

	// Second fetch of the same pool file must be served from cache: no
	// additional origin hit.
	resp = h.get(t, "http://deb.debian.org/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cached pool fetch: status = %d", resp.StatusCode)
	}

	body2 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body2) != string(poolContent) {
		t.Fatalf("cached body = %q, want %q", body2, poolContent)
	}

	if got := h.hitCount("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb"); got != 1 {
		t.Fatalf("origin hit count = %d after cache hit, want 1 (still just the original miss)", got)
	}
}

func TestPoolFile_HashMismatchNotCached(t *testing.T) {
	h := newTestHarness(t)

	realContent := []byte("the real content the index hash matches")
	corruptContent := []byte("a completely different payload served by a broken mirror")
	packagesBody := syntheticPackagesFixture("pool/main/x/xtest/xtest_1.0-1_amd64.deb", realContent)

	h.handleCounting("/debian/dists/bookworm/main/binary-amd64/Packages", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Packages", time.Now(), bytes.NewReader(packagesBody))
	})
	h.handleCounting("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
		// Origin actually serves different bytes than the index promised.
		http.ServeContent(w, r, "xtest.deb", time.Now(), bytes.NewReader(corruptContent))
	})

	resp := h.get(t, "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages", nil)
	_ = resp.Body.Close()

	resp = h.get(t, "http://deb.debian.org/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (client still gets the origin's response)", resp.StatusCode)
	}

	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body) != string(corruptContent) {
		t.Fatalf("client should still receive the origin's actual bytes unmodified; got %q", body)
	}

	ctx := t.Context()
	if _, err := h.handler.Store.Stat(ctx, "deb.debian.org/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb"); err == nil {
		t.Fatal("mismatched content must not be cached, but Stat found an entry")
	}
}

// TestHashMismatch_PassthroughDeduped confirms concurrent requests for the
// same mismatching path share one origin fetch and all receive its bytes
// unmodified, rather than each independently re-fetching.
//
// The origin handler sleeps on every hit, inside a synctest bubble; that's
// what makes the coalescing deterministic rather than a timing gamble: the
// sleep only ends once every other goroutine is blocked, so all n requests
// have arrived and joined as waiters before it returns, both for the
// initial verify fetch and for the fallback fetch that follows it.
func TestHashMismatch_PassthroughDeduped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		const n = 8

		rightContent := []byte("content the Packages index promises the hash for")
		wrongContent := []byte("actual content served, doesn't match the index hash")
		packagesBody := syntheticPackagesFixture("pool/main/x/xtest/xtest_1.0-1_amd64.deb", rightContent)

		h.handleCounting("/debian/dists/bookworm/main/binary-amd64/Packages", func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "Packages", time.Now(), bytes.NewReader(packagesBody))
		})
		h.handleCounting("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(time.Second)
			http.ServeContent(w, r, "xtest.deb", time.Now(), bytes.NewReader(wrongContent))
		})

		resp := h.get(t, "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages", nil)
		_ = resp.Body.Close()

		var wg sync.WaitGroup

		errs := make(chan string, n)

		for range n {
			wg.Go(func() {
				req, err := http.NewRequest(http.MethodGet, "http://deb.debian.org/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", nil)
				if err != nil {
					errs <- err.Error()
					return
				}

				resp, err := h.client.Do(req)
				if err != nil {
					errs <- err.Error()
					return
				}

				defer func() { _ = resp.Body.Close() }()

				body, err := io.ReadAll(resp.Body)
				if err != nil {
					errs <- err.Error()
					return
				}

				if string(body) != string(wrongContent) {
					errs <- fmt.Sprintf("body = %q, want %q", body, wrongContent)
				}
			})
		}

		wg.Wait()
		close(errs)

		for e := range errs {
			t.Error(e)
		}

		if got := h.hitCount("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb"); got != 1 {
			t.Errorf("origin hit count = %d, want 1 (every waiter tails the one fill, whose bytes they get unmodified), not one fetch per waiter", got)
		}
	})
}

// TestDistinctPathPrefixesAreDistinctArchives is the regression test for
// gitlab.com/zygoon/pkgproxy#22: KDE Neon serves its editions as
// <host>/unstable/dists/... and <host>/release/dists/..., which must not
// share a cache entry (or an index namespace).
func TestDistinctPathPrefixesAreDistinctArchives(t *testing.T) {
	h := newTestHarness(t)

	bodies := map[string]string{
		"unstable": "Label: KDE neon - Unstable Edition\n",
		"release":  "Label: KDE neon - User Edition, but longer\n",
	}

	for edition, body := range bodies {
		h.handleCounting("/"+edition+"/dists/resolute/InRelease", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, body)
		})
	}

	// Two rounds: the second is served from cache, where the old key
	// scheme handed one edition's body to the other.
	for range 2 {
		for edition, want := range bodies {
			resp := h.get(t, "http://origin.archive.neon.kde.org/"+edition+"/dists/resolute/InRelease", nil)

			got := mustReadAll(t, resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != http.StatusOK || string(got) != want {
				t.Fatalf("%s: status = %d, body = %q, want %q", edition, resp.StatusCode, got, want)
			}
		}
	}

	for edition := range bodies {
		if got := h.hitCount("/" + edition + "/dists/resolute/InRelease"); got != 1 {
			t.Errorf("%s: origin hit count = %d, want 1 (second round from cache)", edition, got)
		}
	}
}

// TestSameRelativePoolPathInTwoEditions models KDE Neon's layout, verified
// against the live archive: editions share Suite/Codename and pool-relative
// Filenames, but each edition's pool is disjoint and carries different
// bytes, and only Packages.gz (no Packages, no .xz) is published. Each
// edition must fetch, verify against its own Packages.gz, cache and serve
// its own file.
func TestSameRelativePoolPathInTwoEditions(t *testing.T) {
	h := newTestHarness(t)

	const (
		filename  = "pool/main/c/cantor/cantor_1_amd64.deb"
		packages  = "dists/resolute/main/binary-amd64/Packages.gz"
		neonHost  = "origin.archive.neon.kde.org"
		poolURLFn = "http://" + neonHost + "/%s/" + filename
		pkgsURLFn = "http://" + neonHost + "/%s/" + packages
	)

	pool := map[string][]byte{
		"unstable": []byte("cantor built from the unstable edition"),
		"release":  []byte("cantor built from the release edition, different bytes"),
	}

	for edition, content := range pool {
		var gz bytes.Buffer

		zw := gzip.NewWriter(&gz)
		_, _ = zw.Write(syntheticPackagesFixture(filename, content))
		_ = zw.Close()

		pkgsGz := gz.Bytes()

		h.handleCounting("/"+edition+"/"+packages, func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "Packages.gz", time.Now(), bytes.NewReader(pkgsGz))
		})
		h.handleCounting("/"+edition+"/"+filename, func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "cantor.deb", time.Now(), bytes.NewReader(content))
		})
	}

	// Index both editions first, as apt update would, then fetch the pool
	// files; the second round must come from cache.
	for edition := range pool {
		resp := h.get(t, fmt.Sprintf(pkgsURLFn, edition), nil)
		_ = resp.Body.Close()
	}

	for range 2 {
		for edition, want := range pool {
			resp := h.get(t, fmt.Sprintf(poolURLFn, edition), nil)

			got := mustReadAll(t, resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != http.StatusOK || !bytes.Equal(got, want) {
				t.Fatalf("%s: status = %d, body = %q, want %q", edition, resp.StatusCode, got, want)
			}
		}
	}

	for edition := range pool {
		if got := h.hitCount("/" + edition + "/" + filename); got != 1 {
			t.Errorf("%s: pool origin hit count = %d, want 1", edition, got)
		}

		// Each edition's index namespace knows only its own hash.
		hash, ok, err := h.handler.Index.ExpectedHash(t.Context(), neonHost+"/"+edition, filename)
		if err != nil || !ok {
			t.Fatalf("%s: ExpectedHash ok=%v err=%v, want a known hash", edition, ok, err)
		}

		if want := sha256Hex(pool[edition]); !strings.EqualFold(hash.Hex, want) {
			t.Errorf("%s: indexed hash = %s, want %s", edition, hash.Hex, want)
		}
	}
}

func TestRevalidate_ConditionalGetNotModified(t *testing.T) {
	h := newTestHarness(t)

	body, err := os.ReadFile(filepath.Join("..", "..", "testdata", "apt", "debian", "release-bookworm.txt"))
	if err != nil {
		t.Fatal(err)
	}

	lastMod := time.Now().Add(-time.Hour).Truncate(time.Second)

	h.handleCounting("/debian/dists/bookworm/Release", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Release", lastMod, bytes.NewReader(body))
	})

	// Fast-forward the handler's clock past the TTL so the second
	// request revalidates instead of serving straight from cache.
	var now atomic.Int64

	now.Store(time.Now().UnixNano())

	h.handler.Now = func() time.Time { return time.Unix(0, now.Load()) }
	h.handler.RevalidateTTL = time.Minute

	resp := h.get(t, "http://deb.debian.org/debian/dists/bookworm/Release", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first fetch: status = %d", resp.StatusCode)
	}

	body1 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body1) != string(body) {
		t.Fatal("first fetch body mismatch")
	}

	if h.hitCount("/debian/dists/bookworm/Release") != 1 {
		t.Fatalf("expected 1 origin hit after first fetch")
	}

	// Still inside the TTL: no revalidation.
	resp = h.get(t, "http://deb.debian.org/debian/dists/bookworm/Release", nil)
	_ = resp.Body.Close()

	if h.hitCount("/debian/dists/bookworm/Release") != 1 {
		t.Fatalf("expected no origin hit while inside the TTL")
	}

	// Advance past the TTL: next request must revalidate. The origin
	// hasn't changed, so it answers 304 and the proxy re-serves the
	// cached bytes.
	now.Add(2 * time.Minute.Nanoseconds())

	resp = h.get(t, "http://deb.debian.org/debian/dists/bookworm/Release", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revalidated fetch: status = %d", resp.StatusCode)
	}

	body2 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body2) != string(body) {
		t.Fatal("revalidated fetch body mismatch")
	}

	if got := h.hitCount("/debian/dists/bookworm/Release"); got != 2 {
		t.Fatalf("origin hit count = %d, want 2 (the revalidation conditional GET)", got)
	}
}

func TestRevalidate_ContentChanged(t *testing.T) {
	h := newTestHarness(t)
	v1 := []byte("Suite: bookworm\nCodename: bookworm\n")
	v2 := []byte("Suite: bookworm\nCodename: bookworm\nDate: Sun, 12 Jul 2026 00:00:00 UTC\n")

	var current atomic.Pointer[[]byte]

	current.Store(&v1)

	var lastMod atomic.Int64

	lastMod.Store(time.Now().Add(-time.Hour).UnixNano())

	h.handleCounting("/debian/dists/bookworm/Release", func(w http.ResponseWriter, r *http.Request) {
		b := *current.Load()
		http.ServeContent(w, r, "Release", time.Unix(0, lastMod.Load()), bytes.NewReader(b))
	})

	var now atomic.Int64

	now.Store(time.Now().UnixNano())

	h.handler.Now = func() time.Time { return time.Unix(0, now.Load()) }
	h.handler.RevalidateTTL = time.Minute

	resp := h.get(t, "http://deb.debian.org/debian/dists/bookworm/Release", nil)
	body1 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body1) != string(v1) {
		t.Fatalf("body1 = %q, want %q", body1, v1)
	}

	// Origin content changes and its Last-Modified advances.
	current.Store(&v2)
	lastMod.Store(time.Now().UnixNano())
	now.Add(2 * time.Minute.Nanoseconds())

	resp = h.get(t, "http://deb.debian.org/debian/dists/bookworm/Release", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	body2 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body2) != string(v2) {
		t.Fatalf("body2 = %q, want %q (updated content)", body2, v2)
	}
}

// TestRevalidate_StaleAgainstIndex reproduces the reported bug: a cached
// dists/**/Packages.gz object must not keep being served once the index
// (refreshed by a Release/InRelease fetch, independently of this object's
// own RevalidateTTL clock) already expects different content for that
// path — neither via the TTL-fresh fast path, nor via a 304 that would
// otherwise trust an origin whose Last-Modified lags its own content.
func TestRevalidate_StaleAgainstIndex(t *testing.T) {
	h := newTestHarness(t)

	oldBody := []byte("old Packages.gz body, from before the suite rotated")
	newBody := []byte("new Packages.gz body, from after the suite rotated")

	var current atomic.Pointer[[]byte]

	current.Store(&oldBody)

	// The origin's Last-Modified never advances, standing in for a
	// mirror whose Last-Modified lags its actual content — the
	// real-world condition that otherwise lets a conditional GET's 304
	// extend a stale entry's TTL indefinitely.
	lastMod := time.Now().Add(-time.Hour).Truncate(time.Second)

	h.handleCounting("/debian/dists/bookworm/main/binary-amd64/Packages.gz", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Packages.gz", lastMod, bytes.NewReader(*current.Load()))
	})

	var now atomic.Int64

	now.Store(time.Now().UnixNano())

	h.handler.Now = func() time.Time { return time.Unix(0, now.Load()) }
	h.handler.RevalidateTTL = time.Minute

	resp := h.get(t, "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages.gz", nil)
	body1 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body1) != string(oldBody) {
		t.Fatalf("body1 = %q, want %q", body1, oldBody)
	}

	if h.hitCount("/debian/dists/bookworm/main/binary-amd64/Packages.gz") != 1 {
		t.Fatalf("expected 1 origin hit after first fetch")
	}

	// The suite rotates: a Release/InRelease fetch (UpdateRelease is
	// what real Release parsing calls into) now expects different
	// content at this exact path — the object itself hasn't been
	// touched, and remains well inside its own TTL.
	current.Store(&newBody)
	h.handler.Index.UpdateRelease("deb.debian.org/debian", "bookworm", &apt.ReleaseFile{
		Entries: map[string][]apt.Hash{
			"main/binary-amd64/Packages.gz": {{Algo: "SHA256", Hex: sha256Hex(newBody)}},
		},
	})

	// Still inside the TTL: without the index cross-check this would
	// short-circuit straight to the stale cached body.
	resp = h.get(t, "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages.gz", nil)
	body2 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body2) != string(newBody) {
		t.Fatalf("body2 = %q, want %q (index already expects the rotated content)", body2, newBody)
	}

	if got := h.hitCount("/debian/dists/bookworm/main/binary-amd64/Packages.gz"); got != 2 {
		t.Fatalf("expected a second origin hit once the index disagreed with the cached copy, got %d hits", got)
	}
}

// TestRevalidate_StaleAgainstIndex_Offline pins the one exception to
// "offline serves whatever is cached" (docs/design/offline.md §21): an entry the
// index already knows to be superseded is not served, because serving it
// would surface in apt as a hash-sum mismatch. The unconditional fetch it
// forces is refused offline, so the answer is a 502 (which the offline
// middleware turns into a 503) with no request made upstream, although
// the old bytes are in the cache.
func TestRevalidate_StaleAgainstIndex_Offline(t *testing.T) {
	h := newTestHarness(t)

	const archivePath = "/debian/dists/bookworm/main/binary-amd64/Packages.gz"

	oldBody := []byte("old Packages.gz body")
	newBody := []byte("new Packages.gz body")

	h.handleCounting(archivePath, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(oldBody)
	})

	sw := &offline.Switch{}
	h.handler.Offline = sw
	h.handler.Origin = origin.NewHTTPFetcher(&http.Client{Transport: sw.Transport(h.originSrv.Client().Transport)})

	resp := h.get(t, "http://deb.debian.org"+archivePath, nil)
	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body) != string(oldBody) {
		t.Fatalf("body = %q, want %q", body, oldBody)
	}

	sw.Set(true)

	// Offline and consistent with the index, the cached copy is served.
	resp = h.get(t, "http://deb.debian.org"+archivePath, nil)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("offline status = %d, want 200", resp.StatusCode)
	}

	h.handler.Index.UpdateRelease("deb.debian.org/debian", "bookworm", &apt.ReleaseFile{
		Entries: map[string][]apt.Hash{
			"main/binary-amd64/Packages.gz": {{Algo: "SHA256", Hex: sha256Hex(newBody)}},
		},
	})

	resp = h.get(t, "http://deb.debian.org"+archivePath, nil)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 502 for a superseded entry offline", resp.StatusCode)
	}

	if got := h.hitCount(archivePath); got != 1 {
		t.Errorf("origin hits = %d, want 1: nothing may go upstream offline", got)
	}
}

// TestRevalidate_FailureServesStale: a dists/** entry past its TTL whose
// revalidation fails is served from the cache, unless the origin says the
// file is gone or the index says the cached copy is superseded
// (gitlab.com/zygoon/pkgproxy#33).
func TestRevalidate_FailureServesStale(t *testing.T) {
	const archivePath = "/debian/dists/bookworm/main/binary-amd64/Packages"

	cached := []byte("Package: hello\n")

	cases := []struct {
		name       string
		status     int  // what the origin answers the revalidation with
		superseded bool // the index expects other content than the cached copy
		wantStatus int
		wantBody   string
	}{
		{"server error", http.StatusServiceUnavailable, false, http.StatusOK, string(cached)},
		{"unexpected status", http.StatusForbidden, false, http.StatusOK, string(cached)},
		{"gone from origin", http.StatusNotFound, false, http.StatusNotFound, ""},
		{"gone for good", http.StatusGone, false, http.StatusNotFound, ""},
		{"superseded in index", http.StatusServiceUnavailable, true, http.StatusBadGateway, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHarness(t)

			var failing atomic.Bool

			h.handleCounting(archivePath, func(w http.ResponseWriter, r *http.Request) {
				if failing.Load() {
					http.Error(w, "origin trouble", tc.status)
					return
				}

				_, _ = w.Write(cached)
			})

			var now atomic.Int64

			now.Store(time.Now().UnixNano())

			h.handler.Now = func() time.Time { return time.Unix(0, now.Load()) }
			h.handler.RevalidateTTL = time.Minute

			resp := h.get(t, "http://deb.debian.org"+archivePath, nil)
			_ = resp.Body.Close()

			if tc.superseded {
				h.handler.Index.UpdateRelease("deb.debian.org/debian", "bookworm", &apt.ReleaseFile{
					Entries: map[string][]apt.Hash{
						"main/binary-amd64/Packages": {{Algo: "SHA256", Hex: sha256Hex([]byte("Package: other\n"))}},
					},
				})
			}

			failing.Store(true)
			now.Add(2 * time.Minute.Nanoseconds())

			resp = h.get(t, "http://deb.debian.org"+archivePath, nil)
			body := mustReadAll(t, resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}

			if tc.wantStatus == http.StatusOK && string(body) != tc.wantBody {
				t.Errorf("body = %q, want %q", body, tc.wantBody)
			}

			if got := h.hitCount(archivePath); got != 2 {
				t.Errorf("origin hits = %d, want 2 (the revalidation was attempted)", got)
			}
		})
	}
}

// TestRevalidate_StalledOriginServesStale: a revalidation that does not
// finish within RevalidateWait is answered from the cache, and the other
// entries the same origin serves are then answered from the cache without
// asking it again until OriginRetryInterval has passed
// (gitlab.com/zygoon/pkgproxy#33).
func TestRevalidate_StalledOriginServesStale(t *testing.T) {
	const (
		packagesPath = "/debian/dists/bookworm/main/binary-amd64/Packages"
		releasePath  = "/debian/dists/bookworm/Release"
	)

	h := newTestHarness(t)

	var stalling atomic.Bool

	unblock := make(chan struct{})
	// Runs before the harness closes its servers.
	t.Cleanup(func() { close(unblock) })

	for _, p := range []string{packagesPath, releasePath} {
		h.handleCounting(p, func(w http.ResponseWriter, r *http.Request) {
			if stalling.Load() {
				select {
				case <-unblock:
				case <-r.Context().Done():
				}

				return
			}

			_, _ = w.Write([]byte("content of " + p))
		})
	}

	var now atomic.Int64

	now.Store(time.Now().UnixNano())

	h.handler.Now = func() time.Time { return time.Unix(0, now.Load()) }
	h.handler.RevalidateTTL = time.Minute
	h.handler.RevalidateWait = 50 * time.Millisecond
	h.handler.OriginRetryInterval = 5 * time.Minute

	getBody := func(p string) string {
		t.Helper()

		resp := h.get(t, "http://deb.debian.org"+p, nil)
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status = %d, want 200", p, resp.StatusCode)
		}

		return string(mustReadAll(t, resp.Body))
	}

	getBody(packagesPath)
	getBody(releasePath)

	stalling.Store(true)
	now.Add(2 * time.Minute.Nanoseconds())

	start := time.Now()

	if got, want := getBody(packagesPath), "content of "+packagesPath; got != want {
		t.Errorf("stalled revalidation: body = %q, want %q", got, want)
	}

	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("stalled revalidation took %v, want about RevalidateWait", elapsed)
	}

	if got, want := getBody(releasePath), "content of "+releasePath; got != want {
		t.Errorf("origin failing: body = %q, want %q", got, want)
	}

	if got := h.hitCount(releasePath); got != 1 {
		t.Errorf("origin hits for Release = %d, want 1 (a failing origin is not asked again)", got)
	}

	stalling.Store(false)
	now.Add(6 * time.Minute.Nanoseconds())

	getBody(releasePath)

	if got := h.hitCount(releasePath); got != 2 {
		t.Errorf("origin hits for Release = %d, want 2 (asked again after OriginRetryInterval)", got)
	}
}

func TestPassthroughOnly(t *testing.T) {
	h := newTestHarness(t)
	h.handleCounting("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
	})

	resp := h.get(t, "http://deb.debian.org/robots.txt", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body) != "User-agent: *\nDisallow: /\n" {
		t.Fatalf("body = %q", body)
	}

	ctx := t.Context()
	// Passthrough requests are never cached.
	if _, err := h.handler.Store.Stat(ctx, "deb.debian.org/robots.txt"); err == nil {
		t.Fatal("passthrough response should not be cached")
	}
}

func TestRangeRequest_ServedFromCache(t *testing.T) {
	h := newTestHarness(t)
	poolContent := []byte("0123456789ABCDEFGHIJ")
	packagesBody := syntheticPackagesFixture("pool/main/x/xtest/xtest_1.0-1_amd64.deb", poolContent)

	h.handleCounting("/debian/dists/bookworm/main/binary-amd64/Packages", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Packages", time.Now(), bytes.NewReader(packagesBody))
	})
	h.handleCounting("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "xtest.deb", time.Now(), bytes.NewReader(poolContent))
	})

	resp := h.get(t, "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages", nil)
	_ = resp.Body.Close()
	resp = h.get(t, "http://deb.debian.org/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", nil)
	mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if h.hitCount("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb") != 1 {
		t.Fatalf("expected exactly one full-fetch origin hit")
	}

	resp = h.get(t, "http://deb.debian.org/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", map[string]string{
		"Range": "bytes=5-9",
	})
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", resp.StatusCode)
	}

	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body) != "56789" {
		t.Fatalf("range body = %q, want %q", body, "56789")
	}

	wantContentRange := fmt.Sprintf("bytes 5-9/%d", len(poolContent))
	if got := resp.Header.Get("Content-Range"); got != wantContentRange {
		t.Errorf("Content-Range = %q, want %q", got, wantContentRange)
	}
	// The range request must be served from the cache, not the origin.
	if got := h.hitCount("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb"); got != 1 {
		t.Fatalf("origin hit count = %d after range request, want 1 (served from cache)", got)
	}
}

// TestRangeResume_IfRange is the regression test for the second half of
// gitlab.com/zygoon/pkgproxy#22: apt resumes with "Range: bytes=N-" plus
// "If-Range: <Last-Modified of its partial>". If the cached entry has been
// refilled with a different generation since, serving the tail as a 206
// splices two files together; the whole body must be served instead.
func TestRangeResume_IfRange(t *testing.T) {
	h := newTestHarness(t)

	const target = "/debian/dists/bookworm/InRelease"

	body := []byte("0123456789 current generation of the InRelease file")
	lastMod := time.Date(2026, 10, 12, 18, 55, 0, 0, time.UTC)

	h.handleCounting(target, func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "InRelease", lastMod, bytes.NewReader(body))
	})

	const rawURL = "http://deb.debian.org" + target

	resp := h.get(t, rawURL, nil)
	_ = resp.Body.Close()

	cases := []struct {
		name       string
		ifRange    string
		wantStatus int
		wantBody   string
	}{
		{"matching Last-Modified resumes", lastMod.Format(http.TimeFormat), http.StatusPartialContent, string(body[10:])},
		{"partial from an older generation restarts", lastMod.Add(-12 * time.Minute).Format(http.TimeFormat), http.StatusOK, string(body)},
		{"partial from a newer generation restarts", lastMod.Add(time.Hour).Format(http.TimeFormat), http.StatusOK, string(body)},
		{"unparseable validator restarts", "garbage", http.StatusOK, string(body)},
		{"weak entity tag restarts", `W/"x"`, http.StatusOK, string(body)},
		{"no validator resumes (cannot be checked)", "", http.StatusPartialContent, string(body[10:])},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hdr := map[string]string{"Range": "bytes=10-"}
			if c.ifRange != "" {
				hdr["If-Range"] = c.ifRange
			}

			resp := h.get(t, rawURL, hdr)

			got := mustReadAll(t, resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != c.wantStatus || string(got) != c.wantBody {
				t.Fatalf("status = %d, body = %q; want %d, %q", resp.StatusCode, got, c.wantStatus, c.wantBody)
			}

			if c.wantStatus == http.StatusOK && resp.Header.Get("Content-Range") != "" {
				t.Errorf("200 response carries Content-Range %q", resp.Header.Get("Content-Range"))
			}
		})
	}

	if got := h.hitCount(target); got != 1 {
		t.Errorf("origin hit count = %d, want 1 (every case served from cache)", got)
	}
}

// TestPassthroughForwardsIfRange: an uncached resume must carry the
// client's If-Range to the origin, which then does the validation.
func TestPassthroughForwardsIfRange(t *testing.T) {
	h := newTestHarness(t)

	var gotIfRange, gotRange string

	h.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		gotIfRange, gotRange = r.Header.Get("If-Range"), r.Header.Get("Range")
	})

	resp := h.get(t, "http://deb.debian.org/robots.txt", map[string]string{"Range": "bytes=3-", "If-Range": `"v1"`})
	_ = resp.Body.Close()

	if gotRange != "bytes=3-" || gotIfRange != `"v1"` {
		t.Errorf("origin saw Range=%q If-Range=%q, want bytes=3- and %q", gotRange, gotIfRange, `"v1"`)
	}

	resp = h.get(t, "http://deb.debian.org/robots.txt", map[string]string{"If-Range": `"v1"`})
	_ = resp.Body.Close()

	if gotIfRange != "" {
		t.Errorf("If-Range %q forwarded without a Range", gotIfRange)
	}
}

// TestPassthroughConditional: a client revalidating by ETag gets the
// origin's 304, and the 304 claims no Content-Length of 0
// (gitlab.com/zygoon/pkgproxy#35).
func TestPassthroughConditional(t *testing.T) {
	h := newTestHarness(t)

	h.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)

		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}

		_, _ = w.Write([]byte("User-agent: *\n"))
	})

	// The handler itself, not through a server: net/http would strip a
	// 304's Content-Length on the way out and hide the bug.
	req := httptest.NewRequest(http.MethodGet, "http://deb.debian.org/robots.txt", nil)
	req.Header.Set("If-None-Match", `"v1"`)

	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304 (If-None-Match forwarded)", rec.Code)
	}

	if v, ok := rec.Header()["Content-Length"]; ok {
		t.Errorf("304 has Content-Length %q, want none", v)
	}

	if got := rec.Header().Get("ETag"); got != `"v1"` {
		t.Errorf("ETag = %q, want %q", got, `"v1"`)
	}
}

// TestSharedFetchOutlivesItsClient: a client that hangs up while its
// fetch is shared with another must not fail the other one
// (gitlab.com/zygoon/pkgproxy#32).
func TestSharedFetchOutlivesItsClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		const body = "Origin: Debian\n"

		started := make(chan struct{})
		release := make(chan struct{})

		h.handleCounting("/debian/dists/bookworm/Release", func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-release

			_, _ = w.Write([]byte(body))
		})

		const url = "http://deb.debian.org/debian/dists/bookworm/Release"

		ctx, cancel := context.WithCancel(t.Context())

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}

		go func() {
			if resp, err := h.client.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}()

		<-started

		waiter := make(chan *http.Response, 1)

		go func() { waiter <- h.get(t, url, nil) }()

		// Let the second request join the fetch, then hang up the first and
		// let the proxy notice before the origin answers.
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(release)

		resp := <-waiter
		got := mustReadAll(t, resp.Body)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK || string(got) != body {
			t.Errorf("waiter got %d %q, want 200 %q", resp.StatusCode, got, body)
		}

		if n := h.hitCount("/debian/dists/bookworm/Release"); n != 1 {
			t.Errorf("origin hits = %d, want 1 (shared)", n)
		}
	})
}

// TestPassthroughRelaysContentRange: a 206 or 416 from the origin reaches
// the client with the origin's Content-Range, without which a 206 cannot
// be placed in the file being resumed (gitlab.com/zygoon/pkgproxy#31).
func TestPassthroughRelaysContentRange(t *testing.T) {
	h := newTestHarness(t)

	h.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "robots.txt", time.Time{}, strings.NewReader("0123456789"))
	})

	cases := []struct {
		rng          string
		status       int
		contentRange string
		body         string
	}{
		{"bytes=3-", http.StatusPartialContent, "bytes 3-9/10", "3456789"},
		{"bytes=2-4", http.StatusPartialContent, "bytes 2-4/10", "234"},
		{"bytes=20-", http.StatusRequestedRangeNotSatisfiable, "bytes */10", ""},
	}

	for _, tc := range cases {
		t.Run(tc.rng, func(t *testing.T) {
			resp := h.get(t, "http://deb.debian.org/robots.txt", map[string]string{"Range": tc.rng})
			body := mustReadAll(t, resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.status)
			}

			if got := resp.Header.Get("Content-Range"); got != tc.contentRange {
				t.Errorf("Content-Range = %q, want %q", got, tc.contentRange)
			}

			if tc.status == http.StatusPartialContent && string(body) != tc.body {
				t.Errorf("body = %q, want %q", body, tc.body)
			}
		})
	}
}

// TestConditionalGet_ServedFromCache: a client refreshing an index it
// already has (apt update: If-Modified-Since from its local copy) gets a
// bodyless 304 straight from the cache, and a client with an older copy
// gets the new body — neither costs an origin request.
func TestConditionalGet_ServedFromCache(t *testing.T) {
	h := newTestHarness(t)

	const target = "/debian/dists/bookworm/InRelease"

	body := []byte("InRelease contents, generation two")
	lastMod := time.Date(2026, 10, 12, 18, 55, 0, 0, time.UTC)

	h.handleCounting(target, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"gen2"`)
		http.ServeContent(w, r, "InRelease", lastMod, bytes.NewReader(body))
	})

	const rawURL = "http://deb.debian.org" + target

	resp := h.get(t, rawURL, nil)
	_ = resp.Body.Close()

	cases := []struct {
		name       string
		hdr        map[string]string
		wantStatus int
	}{
		{"client copy is current (IMS)", map[string]string{"If-Modified-Since": lastMod.Format(http.TimeFormat)}, http.StatusNotModified},
		{"client copy is newer than ours (IMS)", map[string]string{"If-Modified-Since": lastMod.Add(time.Hour).Format(http.TimeFormat)}, http.StatusNotModified},
		{"client copy is current (INM)", map[string]string{"If-None-Match": `"gen2"`}, http.StatusNotModified},
		{"client copy is older (IMS)", map[string]string{"If-Modified-Since": lastMod.Add(-time.Hour).Format(http.TimeFormat)}, http.StatusOK},
		{"client copy is another generation (INM)", map[string]string{"If-None-Match": `"gen1"`}, http.StatusOK},
		{"unconditional", nil, http.StatusOK},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp := h.get(t, rawURL, c.hdr)

			got := mustReadAll(t, resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != c.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, c.wantStatus)
			}

			if c.wantStatus == http.StatusNotModified {
				if len(got) != 0 {
					t.Errorf("304 carried a body: %q", got)
				}

				if resp.Header.Get("ETag") != `"gen2"` || resp.Header.Get("Last-Modified") != lastMod.Format(http.TimeFormat) {
					t.Errorf("304 validators = %q / %q, want the entry's", resp.Header.Get("ETag"), resp.Header.Get("Last-Modified"))
				}
			} else if string(got) != string(body) {
				t.Errorf("body = %q, want %q", got, body)
			}
		})
	}

	if got := h.hitCount(target); got != 1 {
		t.Errorf("origin hit count = %d, want 1 (every case served from cache)", got)
	}
}

// TestClientCacheControl_ForcesConditionalRevalidation: a client that sends
// Cache-Control: no-cache (apt's Acquire::http::No-Cache) or an exceeded
// max-age gets a conditional revalidation of a dists/** entry before RevalidateTTL
// is up — rate-limited by MinForcedRevalidateInterval, never for plain
// requests, and never for immutable pool files.
func TestClientCacheControl_ForcesConditionalRevalidation(t *testing.T) {
	h := newTestHarness(t)

	const target = "/debian/dists/bookworm/InRelease"

	lastMod := time.Date(2026, 10, 12, 18, 55, 0, 0, time.UTC)
	current := []byte("InRelease generation one")

	var (
		mu     sync.Mutex // guards lastMod, current, sawIMS
		sawIMS []string
	)

	h.handleCounting(target, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		sawIMS = append(sawIMS, r.Header.Get("If-Modified-Since"))
		http.ServeContent(w, r, "InRelease", lastMod, bytes.NewReader(current))
	})

	var now atomic.Int64

	now.Store(time.Now().UnixNano())

	advance := func(d time.Duration) { now.Add(int64(d)) }

	h.handler.Now = func() time.Time { return time.Unix(0, now.Load()) }
	h.handler.RevalidateTTL = 10 * time.Minute
	h.handler.MinForcedRevalidateInterval = 30 * time.Second

	const rawURL = "http://deb.debian.org" + target

	fetch := func(hdr map[string]string) string {
		t.Helper()

		resp := h.get(t, rawURL, hdr)
		defer func() { _ = resp.Body.Close() }()

		return string(mustReadAll(t, resp.Body))
	}

	noCache := map[string]string{"Cache-Control": "no-cache"}

	wantHits := func(step string, want int64) {
		t.Helper()

		if got := h.hitCount(target); got != want {
			t.Fatalf("%s: origin hit count = %d, want %d", step, got, want)
		}
	}

	fetch(nil)
	wantHits("initial fill", 1)

	// Inside the minimum interval a no-cache request cannot reach the origin.
	advance(10 * time.Second)
	fetch(noCache)
	wantHits("no-cache within the minimum interval", 1)

	// Past it, but inside the TTL: a plain request is still a pure hit...
	advance(40 * time.Second)
	fetch(nil)
	wantHits("plain request inside the TTL", 1)

	// ...while no-cache (and its Pragma spelling) revalidates, conditionally.
	fetch(noCache)
	wantHits("no-cache past the minimum interval", 2)

	mu.Lock()
	if got, want := sawIMS[len(sawIMS)-1], lastMod.Format(http.TimeFormat); got != want {
		t.Errorf("forced revalidation sent If-Modified-Since %q, want the entry's Last-Modified %q", got, want)
	}
	mu.Unlock()

	// The 304 refreshed the entry, so the rate limit applies again.
	fetch(noCache)
	wantHits("no-cache right after a revalidation", 2)

	advance(time.Minute)
	fetch(map[string]string{"Pragma": "no-cache"})
	wantHits("Pragma: no-cache", 3)

	// max-age: an entry younger than the client's tolerance is good enough.
	advance(time.Minute)
	fetch(map[string]string{"Cache-Control": "max-age=300"})
	wantHits("max-age=300 on a 1m entry", 3)

	advance(2 * time.Minute)
	fetch(map[string]string{"Cache-Control": "max-age=60"})
	wantHits("max-age=60 on a 3m entry", 4)

	// A real update at the origin: a plain request inside the TTL still
	// gets the cached generation; a forced one revalidates (conditionally,
	// so the origin answers 200 this time) and picks the new one up.
	mu.Lock()
	current = []byte("InRelease generation two, longer")
	lastMod = lastMod.Add(time.Hour)
	mu.Unlock()

	advance(time.Minute)

	if got := fetch(nil); got != "InRelease generation one" {
		t.Fatalf("plain request inside the TTL = %q, want the cached generation", got)
	}

	wantHits("plain request after an origin update", 4)

	if got := fetch(noCache); got != "InRelease generation two, longer" {
		t.Fatalf("no-cache after an origin update = %q, want the new generation", got)
	}

	wantHits("no-cache after an origin update", 5)

	// And everyone after that sees the new generation without more traffic.
	if got := fetch(nil); got != "InRelease generation two, longer" {
		t.Errorf("plain request after the forced refresh = %q, want the new generation", got)
	}

	wantHits("plain request after the forced refresh", 5)
}

// TestClientCacheControl_NeverForcesImmutable: pool files are cached
// forever; no client header changes that.
func TestClientCacheControl_NeverForcesImmutable(t *testing.T) {
	h := newTestHarness(t)

	poolContent := []byte("synthetic .deb content")
	packagesBody := syntheticPackagesFixture("pool/main/x/xtest/xtest_1.0-1_amd64.deb", poolContent)

	h.handleCounting("/debian/dists/bookworm/main/binary-amd64/Packages", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Packages", time.Now(), bytes.NewReader(packagesBody))
	})
	h.handleCounting("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "xtest.deb", time.Now(), bytes.NewReader(poolContent))
	})

	var now atomic.Int64

	now.Store(time.Now().UnixNano())

	h.handler.Now = func() time.Time { return time.Unix(0, now.Load()) }
	h.handler.MinForcedRevalidateInterval = time.Second

	resp := h.get(t, "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages", nil)
	_ = resp.Body.Close()

	for range 3 {
		now.Add(int64(time.Hour))

		resp = h.get(t, "http://deb.debian.org/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", map[string]string{"Cache-Control": "no-cache"})
		_ = resp.Body.Close()
	}

	if got := h.hitCount("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb"); got != 1 {
		t.Errorf("pool origin hit count = %d, want 1: no-cache must not refetch immutable entries", got)
	}
}

func TestGzipPackagesIndexed(t *testing.T) {
	h := newTestHarness(t)
	poolContent := []byte("gz-indexed pool content")
	packagesBody := syntheticPackagesFixture("pool/main/x/xtest/xtest_1.0-1_amd64.deb", poolContent)

	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(packagesBody)
	_ = zw.Close()

	h.handleCounting("/debian/dists/bookworm/main/binary-amd64/Packages.gz", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Packages.gz", time.Now(), bytes.NewReader(gz.Bytes()))
	})
	h.handleCounting("/debian/pool/main/x/xtest/xtest_1.0-1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "xtest.deb", time.Now(), bytes.NewReader(poolContent))
	})

	resp := h.get(t, "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages.gz", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Packages.gz fetch: status = %d", resp.StatusCode)
	}

	_ = resp.Body.Close()

	ctx := t.Context()

	hval, ok, err := h.handler.Index.ExpectedHash(ctx, "deb.debian.org/debian", "pool/main/x/xtest/xtest_1.0-1_amd64.deb")
	if err != nil {
		t.Fatal(err)
	}

	if !ok {
		t.Fatal("expected the gzip-compressed Packages.gz to have populated the index")
	}

	if hval.Hex != sha256Hex(poolContent) {
		t.Errorf("indexed hash = %q, want %q", hval.Hex, sha256Hex(poolContent))
	}
}

// TestByHashFetch_VerifiedFromURL confirms a dists/**/by-hash/<ALGO>/<hex>
// fetch is verified against the hash in its own URL — discovered as a real
// gap via the podman integration test (internal/integration): apt actually
// fetches indices this way whenever Acquire-By-Hash is enabled (which both
// real Debian and Ubuntu archives advertise), and a by-hash path is never
// a key in index.Lookup (that space is Release-entry paths like
// "main/binary-amd64/Packages.xz"), so without this every real by-hash
// fetch cached unverified.
func TestByHashFetch_VerifiedFromURL(t *testing.T) {
	h := newTestHarness(t)
	content := []byte("Packages content served at its own by-hash URL")
	hexHash := sha256Hex(content)
	byHashPath := "/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/" + hexHash

	h.handleCounting(byHashPath, func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Packages", time.Now(), bytes.NewReader(content))
	})

	resp := h.get(t, "http://deb.debian.org"+byHashPath, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body) != string(content) {
		t.Fatalf("body = %q, want %q", body, content)
	}

	ctx := t.Context()

	meta, err := h.handler.Store.Stat(ctx, "deb.debian.org"+byHashPath)
	if err != nil {
		t.Fatalf("Stat: %v (by-hash fetch should have verified and cached)", err)
	}

	if meta.ContentHash != "SHA256:"+hexHash {
		t.Errorf("ContentHash = %q, want %q", meta.ContentHash, "SHA256:"+hexHash)
	}
}

// TestByHashFetch_MismatchNotCached is the negative case: a by-hash URL
// whose actual content doesn't match the hash named in its own path (a
// broken or malicious mirror) must not be cached, exactly like a
// pool/**-with-a-known-index-hash mismatch.
func TestByHashFetch_MismatchNotCached(t *testing.T) {
	h := newTestHarness(t)
	wrongHash := sha256Hex([]byte("this is not the content that will be served"))
	byHashPath := "/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/" + wrongHash

	h.handleCounting(byHashPath, func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Packages", time.Now(), bytes.NewReader([]byte("actually different bytes")))
	})

	resp := h.get(t, "http://deb.debian.org"+byHashPath, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (client still gets the origin's response)", resp.StatusCode)
	}

	_ = resp.Body.Close()

	ctx := t.Context()
	key := "deb.debian.org" + byHashPath

	if _, err := h.handler.Store.Stat(ctx, key); err == nil {
		t.Fatal("mismatched by-hash content must not be cached, but Stat found an entry")
	}
}

// TestByHashPackagesIndexed is the scenario internal/integration's podman
// test actually exercises against real archives: apt fetches a suite's
// Packages index via its by-hash/**/<hex> URL (not the plain "Packages" or
// "Packages.gz" path), and that fetch must still populate the index with
// the pool-file hashes it carries — otherwise every subsequent pool fetch
// in that suite silently falls back to "no known hash" (a real gap this
// test would have caught).
func TestByHashPackagesIndexed(t *testing.T) {
	h := newTestHarness(t)
	poolContent := []byte("by-hash-indexed pool content")
	packagesBody := syntheticPackagesFixture("pool/main/x/xtest/xtest_1.0-1_amd64.deb", poolContent)
	hexHash := sha256Hex(packagesBody)
	byHashPath := "/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/" + hexHash

	h.handleCounting(byHashPath, func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Packages", time.Now(), bytes.NewReader(packagesBody))
	})

	resp := h.get(t, "http://deb.debian.org"+byHashPath, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	_ = resp.Body.Close()

	ctx := t.Context()

	hval, ok, err := h.handler.Index.ExpectedHash(ctx, "deb.debian.org/debian", "pool/main/x/xtest/xtest_1.0-1_amd64.deb")
	if err != nil {
		t.Fatal(err)
	}

	if !ok {
		t.Fatal("expected the by-hash-fetched Packages content to have populated the index")
	}

	if hval.Hex != sha256Hex(poolContent) {
		t.Errorf("indexed hash = %q, want %q", hval.Hex, sha256Hex(poolContent))
	}
}

// TestByHashSourcesIndexed is the Sources-index counterpart: a by-hash URL
// under a "source" (not "binary-<arch>") directory must be recognized and
// parsed as a Sources file, not a Packages file.
func TestByHashSourcesIndexed(t *testing.T) {
	h := newTestHarness(t)
	sourcesBody := []byte(`Package: xtest
Binary: xtest
Version: 1.0-1
Maintainer: Test <test@example.org>
Architecture: any
Format: 3.0 (quilt)
Files:
 00000000000000000000000000000000 2565 xtest_1.0-1.dsc
Checksums-Sha256:
 ` + sha256Hex([]byte("dsc content")) + ` 2565 xtest_1.0-1.dsc
Directory: pool/main/x/xtest
Priority: source
Section: devel
`)
	hexHash := sha256Hex(sourcesBody)
	byHashPath := "/debian/dists/bookworm/main/source/by-hash/SHA256/" + hexHash

	h.handleCounting(byHashPath, func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Sources", time.Now(), bytes.NewReader(sourcesBody))
	})

	resp := h.get(t, "http://deb.debian.org"+byHashPath, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	_ = resp.Body.Close()

	ctx := t.Context()

	hval, ok, err := h.handler.Index.ExpectedHash(ctx, "deb.debian.org/debian", "pool/main/x/xtest/xtest_1.0-1.dsc")
	if err != nil {
		t.Fatal(err)
	}

	if !ok {
		t.Fatal("expected the by-hash-fetched Sources content to have populated the index")
	}

	if hval.Hex != sha256Hex([]byte("dsc content")) {
		t.Errorf("indexed hash = %q, want %q", hval.Hex, sha256Hex([]byte("dsc content")))
	}
}

// rawConnect dials proxyAddr directly and writes a raw "CONNECT target
// HTTP/1.1" request line, the way apt (or Go's own Transport, for real
// https:// tunneling) does — h.client's Transport.Proxy machinery
// special-cases CONNECT for its own tunneling and can't be used to drive it
// as a test client here. Returns the parsed response and the still-open
// connection (positioned right after the response, ready for tunnel
// bytes on a 200).
func rawConnect(t *testing.T, h *testHarness, target string) (*http.Response, net.Conn) {
	t.Helper()

	conn, err := h.proxySrv.Client().Transport.(*http.Transport).DialContext(t.Context(), "tcp", "pkgproxy.example:80")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		t.Fatal(err)
	}

	br := bufio.NewReader(conn)

	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	// Any bytes buffered by br past the response headers (there
	// shouldn't be any in these tests) would otherwise be invisible to
	// callers reading straight from conn afterward.
	return resp, &bufReaderConn{Conn: conn, br: br}
}

// bufReaderConn routes Read through the bufio.Reader that already consumed
// (and may have over-read into) the response, so a caller that carries on
// reading raw tunnel bytes from the connection doesn't lose any.
type bufReaderConn struct {
	net.Conn
	br *bufio.Reader
}

func (c *bufReaderConn) Read(p []byte) (int, error) { return c.br.Read(p) }

func TestConnect_WrongPortForbidden(t *testing.T) {
	h := newTestHarness(t)

	resp, conn := rawConnect(t, h, "origin.example:8080")
	defer func() { _ = conn.Close() }()
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
}

func TestConnect_DialFailureBadGateway(t *testing.T) {
	h := newTestHarness(t)
	h.handler.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, fmt.Errorf("simulated dial failure")
	}

	resp, conn := rawConnect(t, h, "origin.example:443")
	defer func() { _ = conn.Close() }()
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
}

func TestConnect_TunnelsBothDirections(t *testing.T) {
	h := newTestHarness(t)

	// Stand-in "TLS origin": the far end of a pipe that echoes a fixed
	// exchange, so the test can assert bytes actually cross the tunnel
	// in both directions. The tunnel is content-agnostic, so a real TLS
	// handshake isn't needed to prove it relays correctly.
	originConn, tunnelConn := net.Pipe()

	go func() {
		conn := originConn

		defer func() { _ = conn.Close() }()

		buf := make([]byte, len("ping"))
		if _, err := io.ReadFull(conn, buf); err != nil {
			return
		}

		if string(buf) == "ping" {
			_, _ = conn.Write([]byte("pong"))
		}
	}()

	h.handler.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "origin.example:443" {
			t.Errorf("dial addr = %q, want the CONNECT target", addr)
		}

		return tunnelConn, nil
	}

	resp, conn := rawConnect(t, h, "origin.example:443")
	defer func() { _ = conn.Close() }()

	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))

	got := make([]byte, len("pong"))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}

	if string(got) != "pong" {
		t.Fatalf("tunnel roundtrip = %q, want %q", got, "pong")
	}
}

// TestHashMismatch_FallbackNotJoinedByCacheFetch: a dists/** request that
// arrives while another request's hash-mismatch fallback is fetching the
// same file must not join that fallback as if it were a cache fetch: it
// would then find nothing cached and answer 500 (gitlab.com/zygoon/pkgproxy#38).
func TestHashMismatch_FallbackNotJoinedByCacheFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		const path = "/debian/dists/bookworm/main/binary-amd64/Packages"

		wrong := []byte("Package: not-what-the-index-says\n")

		var calls atomic.Int32

		fallbackStarted := make(chan struct{})
		release := make(chan struct{})

		h.handleCounting(path, func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 2 {
				// The first request's fallback: hold it open.
				close(fallbackStarted)
				<-release
			}

			_, _ = w.Write(wrong)
		})

		h.handler.Index.UpdateRelease("deb.debian.org/debian", "bookworm", &apt.ReleaseFile{
			Entries: map[string][]apt.Hash{
				"main/binary-amd64/Packages": {{Algo: "SHA256", Hex: sha256Hex([]byte("Package: right\n"))}},
			},
		})

		first := make(chan int, 1)

		go func() {
			resp := h.get(t, "http://deb.debian.org"+path, nil)
			_ = resp.Body.Close()
			first <- resp.StatusCode
		}()

		<-fallbackStarted

		second := make(chan int, 1)

		go func() {
			resp := h.get(t, "http://deb.debian.org"+path, nil)
			_ = resp.Body.Close()
			second <- resp.StatusCode
		}()

		// Let the second request reach the proxy while the fallback runs.
		synctest.Wait()
		close(release)

		if got := <-first; got != http.StatusOK {
			t.Errorf("first request: status %d, want 200 (the origin's bytes)", got)
		}

		if got := <-second; got != http.StatusOK {
			t.Errorf("second request: status %d, want 200 (the origin's bytes)", got)
		}
	})
}
