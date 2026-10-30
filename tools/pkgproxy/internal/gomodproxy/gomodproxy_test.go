// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package gomodproxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb"
	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/mod/sumdb/note"
	"golang.org/x/mod/zip"

	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/store"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// The module and version most tests run against. example.com/m is a
// valid, dot-leading module path; v1.0.0 is canonical and consistent
// with the path's (absent) major version suffix.
const (
	testModule  = "example.com/m"
	testVersion = "v1.0.0"
)

var testModBytes = []byte("module example.com/m\n\ngo 1.21\n")

// testHarness wires a Handler to a fake upstream module proxy the way a
// deployment wires it between the go command (via GOPROXY) and
// proxy.golang.org: one fixed upstream, one fixed base path. Both servers
// live on httptest's in-memory network, so a harness made inside a
// synctest bubble runs entirely in it.
type testHarness struct {
	t        *testing.T
	mux      *http.ServeMux
	upstream *httptest.Server
	proxy    *httptest.Server
	client   *http.Client
	handler  *Handler
	store    *memstore.Store
	hits     map[string]*int64
	hitsMu   sync.Mutex
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	h := &testHarness{t: t, mux: http.NewServeMux(), hits: map[string]*int64{}}
	h.upstream = httptest.NewTestServer(t, h.mux)

	h.store = memstore.New()
	h.handler = &Handler{
		Store:     h.store,
		Upstream:  &url.URL{Scheme: "http", Host: "upstream.example"},
		BasePath:  "/go",
		Transport: h.upstream.Client().Transport,
	}
	h.proxy = httptest.NewTestServer(t, h.handler)
	h.client = h.proxy.Client()

	return h
}

// handleCounting registers a handler at pattern on the fake upstream
// mux, counting how many times the upstream was actually contacted for
// it (the point of the proxy: cache hits must not reach it).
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

// killUpstream makes every later upstream fetch fail at the transport
// level, with no HTTP status at all. The dial fails immediately rather
// than going to a closed local port: whether that is refused at once
// or silently dropped (WSL2's mirrored networking drops it, leaving the
// dial to time out after 30s) depends on the host.
func (h *testHarness) killUpstream() {
	h.upstream.Close()
	h.handler.Transport = &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("upstream is dead")
		},
	}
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

// do issues one request against the proxy and returns the response. The
// caller closes the body.
func (h *testHarness) do(t *testing.T, method, path string) *http.Response {
	t.Helper()

	req, err := http.NewRequest(method, h.proxy.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	return resp
}

// get issues a GET and returns the status and full body.
func (h *testHarness) get(t *testing.T, path string) (int, []byte) {
	t.Helper()

	resp := h.do(t, http.MethodGet, path)
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	return resp.StatusCode, body
}

// stat returns the store's metadata for key, or ok=false if the key is
// not cached.
func (h *testHarness) stat(t *testing.T, key string) (meta store.ObjectMeta, ok bool) {
	t.Helper()

	meta, err := h.store.Stat(context.Background(), key)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.ObjectMeta{}, false
		}

		t.Fatal(err)
	}

	return meta, true
}

// h1Hash is the go.sum hash form for a .mod file's content: dirhash.Hash1
// over a single file literally named "go.mod" — matching
// cmd/go/internal/modfetch's own goModSum, and the Handler's own
// verifyAgainstSumdb computation (see fetchAndStoreImmutable).
func h1Hash(data []byte) string {
	hash, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	})
	if err != nil {
		panic(err)
	}

	return hash
}

// buildModuleZip builds a valid module zip for m containing the named
// files (paths relative to the module root) and returns both the zip
// bytes and dirhash's hash of them — the hash a checksum database
// records for the version.
func buildModuleZip(t *testing.T, m module.Version, files map[string][]byte) ([]byte, string) {
	t.Helper()

	root := t.TempDir()
	for name, data := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var buf bytes.Buffer
	if err := zip.CreateFromDir(&buf, m, root); err != nil {
		t.Fatal(err)
	}

	zipBytes := buf.Bytes()

	// dirhash.HashZip takes a file path, not a reader.
	zipPath := filepath.Join(t.TempDir(), "module.zip")
	if err := os.WriteFile(zipPath, zipBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	zipHash, err := dirhash.HashZip(zipPath, dirhash.DefaultHash)
	if err != nil {
		t.Fatal(err)
	}

	return zipBytes, zipHash
}

// testSumdbOps is a sumdb.ClientOps implementation for tests: direct
// fetches from a (test) checksum database server, file-backed config
// and cache under a temp dir. It exists because the production
// sumdbClientOps is hard-wired to the real sum.golang.org, which tests
// obviously don't want to contact.
type testSumdbOps struct {
	key      string
	base     string
	cacheDir string
	client   *http.Client
}

func (o *testSumdbOps) ReadRemote(path string) ([]byte, error) {
	resp, err := o.client.Get(o.base + path)
	if err != nil {
		return nil, err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)

		return nil, fmt.Errorf("testSumdbOps: status %d for %s", resp.StatusCode, o.base+path)
	}

	return io.ReadAll(resp.Body)
}

func (o *testSumdbOps) ReadConfig(file string) ([]byte, error) {
	if file == "key" {
		return []byte(o.key), nil
	}

	data, err := os.ReadFile(filepath.Join(o.cacheDir, file))
	if errors.Is(err, fs.ErrNotExist) {
		return []byte{}, nil // bootstrap
	}

	return data, err
}

func (o *testSumdbOps) WriteConfig(file string, old, new []byte) error {
	if file == "key" {
		return errors.New("testSumdbOps: cannot write key")
	}

	path := filepath.Join(o.cacheDir, file)
	data, err := os.ReadFile(path)

	switch {
	case err == nil && !bytes.Equal(data, old):
		return sumdb.ErrWriteConflict
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	return os.WriteFile(path, new, 0o644)
}

func (o *testSumdbOps) ReadCache(file string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(o.cacheDir, file))
	if err == nil && len(data) == 0 {
		return nil, &fs.PathError{Op: "read", Path: filepath.Join(o.cacheDir, file), Err: fs.ErrNotExist}
	}

	return data, err
}

func (o *testSumdbOps) WriteCache(file string, data []byte) {
	path := filepath.Join(o.cacheDir, file)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, data, 0o644)
}

func (o *testSumdbOps) Log(string) {}

func (o *testSumdbOps) SecurityError(string) {}

// testSumdbName is the checksum database name test keypairs are
// generated under.
const testSumdbName = "testsum.example"

// newTestSumdb stands up a real checksum database test server (real
// Merkle tree, real signatures) signed with signerKey, and a client
// that trusts verifierKey. If either is empty, one fresh keypair is
// generated and the server signs with its signer half while the client
// trusts its verifier half — the normal, trusted case. Passing a
// signerKey from a *different* keypair than the client trusts builds
// the security-error case.
func newTestSumdb(t *testing.T, signerKey, verifierKey string, gosum func(path, vers string) ([]byte, error)) *sumdb.Client {
	t.Helper()

	var err error

	if signerKey == "" {
		signerKey, verifierKey, err = note.GenerateKey(rand.Reader, testSumdbName)
		if err != nil {
			t.Fatal(err)
		}
	}

	if verifierKey == "" {
		// The caller supplied only a signer (the untrusted-key case):
		// the client trusts a different, unrelated key.
		_, verifierKey, err = note.GenerateKey(rand.Reader, testSumdbName)
		if err != nil {
			t.Fatal(err)
		}
	}

	ts := sumdb.NewTestServer(signerKey, gosum)
	srv := httptest.NewServer(sumdb.NewServer(ts))
	t.Cleanup(srv.Close)

	ops := &testSumdbOps{
		key:      verifierKey,
		base:     srv.URL,
		cacheDir: t.TempDir(),
		client:   &http.Client{},
	}

	return sumdb.NewClient(ops)
}

// modRecord is the go.sum record (both lines) a checksum database holds
// for testModule@testVersion.
func modRecord(zipHash string) []byte {
	return []byte(fmt.Sprintf("%s %s %s\n%s %s/go.mod %s\n",
		testModule, testVersion, zipHash,
		testModule, testVersion, h1Hash(testModBytes)))
}

// TestModFetchCacheVerify walks the immutable .mod happy path with
// checksum database verification on: a miss fetches from upstream once,
// verifies against sumdb, commits, and serves; a hit serves from the
// cache with no upstream contact; the committed metadata carries the
// right hash and the immutable flag.
func TestModFetchCacheVerify(t *testing.T) {
	h := newTestHarness(t)
	_, zipHash := buildModuleZip(t, module.Version{Path: testModule, Version: testVersion},
		map[string][]byte{"go.mod": testModBytes})
	h.handler.Sumdb = newTestSumdb(t, "", "", func(path, vers string) ([]byte, error) {
		if path != testModule || vers != testVersion {
			t.Errorf("unexpected sumdb lookup: %s@%s", path, vers)
		}

		return modRecord(zipHash), nil
	})

	key := testModule + "/@v/" + testVersion + ".mod"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(testModBytes)
	})

	status, body := h.get(t, "/go/"+key)
	if status != http.StatusOK || !bytes.Equal(body, testModBytes) {
		t.Fatalf("first GET: status %d body %q, want 200 %q", status, body, testModBytes)
	}

	if got := h.hitCount("/" + key); got != 1 {
		t.Fatalf("upstream hits after miss: %d, want 1", got)
	}

	meta, ok := h.stat(t, key)
	if !ok {
		t.Fatal("entry not committed to the store")
	}

	if !meta.Immutable {
		t.Error("immutable entry committed without the Immutable flag")
	}

	if meta.ContentHash != h1Hash(testModBytes) {
		t.Errorf("ContentHash %q, want %q", meta.ContentHash, h1Hash(testModBytes))
	}

	if meta.Size != int64(len(testModBytes)) {
		t.Errorf("Size %d, want %d", meta.Size, len(testModBytes))
	}

	status, body = h.get(t, "/go/"+key)
	if status != http.StatusOK || !bytes.Equal(body, testModBytes) {
		t.Fatalf("second GET: status %d body %q, want 200 %q", status, body, testModBytes)
	}

	if got := h.hitCount("/" + key); got != 1 {
		t.Fatalf("upstream hits after hit: %d, want 1 (cache hit must not fetch)", got)
	}
}

// TestZipFetchCacheVerify is the same happy path for .zip: the fetched
// zip must be a valid module zip (dirhash enforces the layout) whose
// hash matches the checksum database's record, and must round-trip to
// the client byte-identical.
func TestZipFetchCacheVerify(t *testing.T) {
	h := newTestHarness(t)
	zipBytes, zipHash := buildModuleZip(t, module.Version{Path: testModule, Version: testVersion},
		map[string][]byte{
			"go.mod":    testModBytes,
			"doc.txt":   []byte("hello\n"),
			"sub/inner": []byte("inner\n"),
		})
	h.handler.Sumdb = newTestSumdb(t, "", "", func(path, vers string) ([]byte, error) {
		if path != testModule || vers != testVersion {
			t.Errorf("unexpected sumdb lookup: %s@%s", path, vers)
		}

		return modRecord(zipHash), nil
	})

	key := testModule + "/@v/" + testVersion + ".zip"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zipBytes)
	})

	status, body := h.get(t, "/go/"+key)
	if status != http.StatusOK || !bytes.Equal(body, zipBytes) {
		t.Fatalf("first GET: status %d, %d bytes, want 200 and %d identical bytes", status, len(body), len(zipBytes))
	}

	if got := h.hitCount("/" + key); got != 1 {
		t.Fatalf("upstream hits after miss: %d, want 1", got)
	}

	meta, ok := h.stat(t, key)
	if !ok {
		t.Fatal("zip not committed to the store")
	}

	if meta.ContentHash != zipHash {
		t.Errorf("ContentHash %q, want %q", meta.ContentHash, zipHash)
	}

	if ct := h.do(t, http.MethodGet, "/go/"+key).Header.Get("Content-Type"); ct != "application/zip" {
		t.Errorf("Content-Type %q, want application/zip", ct)
	}
}

// TestSumdbMismatch verifies a fetched .mod whose hash disagrees with
// the checksum database is refused: 502 to the client, nothing cached,
// and — because v1 does no negative caching — the next request retries
// upstream.
func TestSumdbMismatch(t *testing.T) {
	h := newTestHarness(t)
	// The database records the go.mod hash of different content than
	// what upstream actually serves for this .mod fetch.
	wrongHash := h1Hash([]byte("module example.com/m\n\ngo 1.22\n"))
	h.handler.Sumdb = newTestSumdb(t, "", "", func(path, vers string) ([]byte, error) {
		return []byte(fmt.Sprintf("%s %s/go.mod %s\n", testModule, testVersion, wrongHash)), nil
	})

	key := testModule + "/@v/" + testVersion + ".mod"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(testModBytes)
	})

	if status, _ := h.get(t, "/go/"+key); status != http.StatusBadGateway {
		t.Fatalf("first GET: status %d, want 502", status)
	}

	if _, ok := h.stat(t, key); ok {
		t.Fatal("mismatching content was cached")
	}

	if status, _ := h.get(t, "/go/"+key); status != http.StatusBadGateway {
		t.Fatalf("second GET: status %d, want 502", status)
	}

	if got := h.hitCount("/" + key); got != 2 {
		t.Fatalf("upstream hits: %d, want 2 (no negative caching, retry upstream)", got)
	}
}

// TestSumdbSecurity verifies that a checksum database whose signatures
// don't verify (ErrSecurity) leads to the same refusal as a hash
// mismatch: unauthenticated records can't authenticate the fetch.
func TestSumdbSecurity(t *testing.T) {
	h := newTestHarness(t)

	// The server signs with one key; the client trusts another.
	skey, _, err := note.GenerateKey(rand.Reader, testSumdbName)
	if err != nil {
		t.Fatal(err)
	}

	_, zipHash := buildModuleZip(t, module.Version{Path: testModule, Version: testVersion},
		map[string][]byte{"go.mod": testModBytes})
	h.handler.Sumdb = newTestSumdb(t, skey, "", func(path, vers string) ([]byte, error) {
		return modRecord(zipHash), nil
	})

	key := testModule + "/@v/" + testVersion + ".mod"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(testModBytes)
	})

	if status, _ := h.get(t, "/go/"+key); status != http.StatusBadGateway {
		t.Fatalf("GET: status %d, want 502", status)
	}

	if _, ok := h.stat(t, key); ok {
		t.Fatal("content verified against an untrusted database was cached")
	}
}

// TestSumdbGap verifies the gap stance: a checksum database that is
// unreachable (a transport error, not a security error) does not block
// caching — the content is cached unverified and served, and the
// client's own go.sum/sumdb check remains the backstop.
func TestSumdbGap(t *testing.T) {
	h := newTestHarness(t)

	skey, vkey, err := note.GenerateKey(rand.Reader, testSumdbName)
	if err != nil {
		t.Fatal(err)
	}

	// A database server that's already closed: every lookup is a
	// transport error.
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()

	_ = skey

	ops := &testSumdbOps{
		key:      vkey,
		base:     base,
		cacheDir: t.TempDir(),
		client:   &http.Client{},
	}
	h.handler.Sumdb = sumdb.NewClient(ops)

	key := testModule + "/@v/" + testVersion + ".mod"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(testModBytes)
	})

	status, body := h.get(t, "/go/"+key)
	if status != http.StatusOK || !bytes.Equal(body, testModBytes) {
		t.Fatalf("GET: status %d body %q, want 200 %q (gap: cache unverified)", status, body, testModBytes)
	}

	if _, ok := h.stat(t, key); !ok {
		t.Fatal("content was not cached despite the database being unreachable")
	}
}

// TestSumdbOff verifies that with no checksum database configured the
// fetch is still hash-recorded and cached, without any sumdb contact.
func TestSumdbOff(t *testing.T) {
	h := newTestHarness(t)
	// Sumdb stays nil.

	key := testModule + "/@v/" + testVersion + ".mod"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(testModBytes)
	})

	status, body := h.get(t, "/go/"+key)
	if status != http.StatusOK || !bytes.Equal(body, testModBytes) {
		t.Fatalf("GET: status %d body %q, want 200 %q", status, body, testModBytes)
	}

	meta, ok := h.stat(t, key)
	if !ok {
		t.Fatal("entry not committed")
	}

	if meta.ContentHash != h1Hash(testModBytes) {
		t.Errorf("ContentHash %q, want %q", meta.ContentHash, h1Hash(testModBytes))
	}
}

// TestInvalidZipRefused verifies a .zip upstream response that fails
// dirhash's module-zip layout validation is refused with a 502 and
// never cached, even with sumdb off (the hash is uncomputable).
func TestInvalidZipRefused(t *testing.T) {
	h := newTestHarness(t)

	key := testModule + "/@v/" + testVersion + ".zip"
	notAZip := []byte("definitely not a zip file")

	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(notAZip)
	})

	if status, _ := h.get(t, "/go/"+key); status != http.StatusBadGateway {
		t.Fatalf("GET: status %d, want 502", status)
	}

	if _, ok := h.stat(t, key); ok {
		t.Fatal("invalid zip was cached")
	}
}

// TestUpstreamStatusPassthroughImmutable verifies non-200 upstream
// statuses on immutable endpoints are reproduced to the client and
// never cached: 404 and 410 in particular must reach the go command so
// a comma-separated GOPROXY list can fall back to the next source.
func TestUpstreamStatusPassthroughImmutable(t *testing.T) {
	for _, tc := range []struct {
		status int
	}{
		{http.StatusNotFound},
		{http.StatusGone},
		{http.StatusInternalServerError},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			h := newTestHarness(t)

			key := testModule + "/@v/" + testVersion + ".mod"
			h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, http.StatusText(tc.status), tc.status)
			})

			if status, _ := h.get(t, "/go/"+key); status != tc.status {
				t.Fatalf("GET: status %d, want %d", status, tc.status)
			}

			if _, ok := h.stat(t, key); ok {
				t.Fatal("a failed fetch was cached")
			}
		})
	}
}

// TestUpstreamTransportErrorImmutable verifies a transport failure
// (no status at all) on an immutable endpoint becomes a 502.
func TestUpstreamTransportErrorImmutable(t *testing.T) {
	h := newTestHarness(t)

	key := testModule + "/@v/" + testVersion + ".mod"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(testModBytes)
	})

	h.killUpstream()

	if status, _ := h.get(t, "/go/"+key); status != http.StatusBadGateway {
		t.Fatalf("GET: status %d, want 502", status)
	}

	if _, ok := h.stat(t, key); ok {
		t.Fatal("a failed fetch was cached")
	}
}

// TestListTTL verifies the mutable list endpoint's TTL behavior: served
// from the cache while fresh, re-fetched once the TTL expires.
func TestListTTL(t *testing.T) {
	h := newTestHarness(t)

	var now time.Time
	now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h.handler.Now = func() time.Time { return now }
	h.handler.RevalidateTTL = time.Minute

	listBody := []byte("v1.0.0\nv1.1.0\n")
	key := testModule + "/@v/list"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(listBody)
	})

	status, body := h.get(t, "/go/"+key)
	if status != http.StatusOK || !bytes.Equal(body, listBody) {
		t.Fatalf("first GET: status %d body %q, want 200 %q", status, body, listBody)
	}

	if got := h.hitCount("/" + key); got != 1 {
		t.Fatalf("upstream hits after miss: %d, want 1", got)
	}

	// Still fresh: served from cache.
	now = now.Add(30 * time.Second)
	status, body = h.get(t, "/go/"+key)

	if status != http.StatusOK || !bytes.Equal(body, listBody) {
		t.Fatalf("fresh GET: status %d body %q, want 200 %q", status, body, listBody)
	}

	if got := h.hitCount("/" + key); got != 1 {
		t.Fatalf("upstream hits while fresh: %d, want 1", got)
	}

	// TTL expired: re-fetched.
	now = now.Add(40 * time.Second)
	status, body = h.get(t, "/go/"+key)

	if status != http.StatusOK || !bytes.Equal(body, listBody) {
		t.Fatalf("stale GET: status %d body %q, want 200 %q", status, body, listBody)
	}

	if got := h.hitCount("/" + key); got != 2 {
		t.Fatalf("upstream hits after TTL: %d, want 2", got)
	}
}

// TestStaleServedOnUpstreamFailure verifies an expired mutable entry
// whose re-fetch fails (upstream error status or transport failure) is
// still served — stale beats down.
func TestStaleServedOnUpstreamFailure(t *testing.T) {
	t.Run("upstream error status", func(t *testing.T) {
		h := newTestHarness(t)

		var now time.Time
		now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		h.handler.Now = func() time.Time { return now }
		h.handler.RevalidateTTL = time.Minute

		listBody := []byte("v1.0.0\n")
		key := testModule + "/@v/list"
		fail := false

		h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
			if fail {
				http.Error(w, "boom", http.StatusInternalServerError)

				return
			}

			_, _ = w.Write(listBody)
		})

		if status, body := h.get(t, "/go/"+key); status != http.StatusOK || !bytes.Equal(body, listBody) {
			t.Fatalf("first GET: status %d body %q, want 200 %q", status, body, listBody)
		}

		now = now.Add(2 * time.Minute)
		fail = true
		status, body := h.get(t, "/go/"+key)

		if status != http.StatusOK || !bytes.Equal(body, listBody) {
			t.Fatalf("stale GET: status %d body %q, want 200 %q (stale served)", status, body, listBody)
		}
	})

	t.Run("transport failure", func(t *testing.T) {
		h := newTestHarness(t)

		var now time.Time
		now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		h.handler.Now = func() time.Time { return now }
		h.handler.RevalidateTTL = time.Minute

		listBody := []byte("v1.0.0\n")
		key := testModule + "/@v/list"
		h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(listBody)
		})

		if status, body := h.get(t, "/go/"+key); status != http.StatusOK || !bytes.Equal(body, listBody) {
			t.Fatalf("first GET: status %d body %q, want 200 %q", status, body, listBody)
		}

		now = now.Add(2 * time.Minute)

		h.killUpstream()

		status, body := h.get(t, "/go/"+key)
		if status != http.StatusOK || !bytes.Equal(body, listBody) {
			t.Fatalf("stale GET: status %d body %q, want 200 %q (stale served)", status, body, listBody)
		}
	})
}

// TestListNotFoundPassthrough verifies a 404 list is passed through and
// not cached (no negative caching in v1): the go command's GOPROXY
// fallback depends on seeing the 404, and a later publish must be
// visible without a proxy restart.
func TestListNotFoundPassthrough(t *testing.T) {
	h := newTestHarness(t)

	key := testModule + "/@v/list"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	if status, _ := h.get(t, "/go/"+key); status != http.StatusNotFound {
		t.Fatalf("first GET: status %d, want 404", status)
	}

	if _, ok := h.stat(t, key); ok {
		t.Fatal("a 404 was cached")
	}

	if status, _ := h.get(t, "/go/"+key); status != http.StatusNotFound {
		t.Fatalf("second GET: status %d, want 404", status)
	}

	if got := h.hitCount("/" + key); got != 2 {
		t.Fatalf("upstream hits: %d, want 2", got)
	}
}

// TestLatestAndInfoEndpoints verifies the remaining two mutable
// endpoints: @latest and .info (including a branch-name version, which
// the protocol allows .info to carry), each TTL-cached.
func TestLatestAndInfoEndpoints(t *testing.T) {
	h := newTestHarness(t)

	var now time.Time
	now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h.handler.Now = func() time.Time { return now }
	h.handler.RevalidateTTL = time.Minute

	latestBody := []byte(`{"Version":"v1.1.0"}`)

	h.handleCounting("/"+testModule+"/@latest", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(latestBody)
	})

	status, body := h.get(t, "/go/"+testModule+"/@latest")
	if status != http.StatusOK || !bytes.Equal(body, latestBody) {
		t.Fatalf("@latest GET: status %d body %q, want 200 %q", status, body, latestBody)
	}

	if ct := h.do(t, http.MethodGet, "/go/"+testModule+"/@latest").Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("@latest Content-Type %q, want application/json", ct)
	}

	if got := h.hitCount("/" + testModule + "/@latest"); got != 1 {
		t.Fatalf("@latest upstream hits: %d, want 1", got)
	}

	infoBody := []byte(`{"Version":"v1.0.0","Time":"2024-01-01T00:00:00Z"}`)

	h.handleCounting("/"+testModule+"/@v/v1.0.0.info", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(infoBody)
	})

	status, body = h.get(t, "/go/"+testModule+"/@v/v1.0.0.info")
	if status != http.StatusOK || !bytes.Equal(body, infoBody) {
		t.Fatalf(".info GET: status %d body %q, want 200 %q", status, body, infoBody)
	}

	// A branch name as the version: legal for .info, resolved upstream.
	branchInfo := []byte(`{"Version":"v2.2.2"}`)

	h.handleCounting("/"+testModule+"/@v/main.info", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(branchInfo)
	})

	status, body = h.get(t, "/go/"+testModule+"/@v/main.info")
	if status != http.StatusOK || !bytes.Equal(body, branchInfo) {
		t.Fatalf("branch .info GET: status %d body %q, want 200 %q", status, body, branchInfo)
	}

	// .info is TTL-cached like the other mutable endpoints.
	now = now.Add(30 * time.Second)
	status, body = h.get(t, "/go/"+testModule+"/@v/main.info")

	if status != http.StatusOK || !bytes.Equal(body, branchInfo) {
		t.Fatalf("fresh branch .info GET: status %d body %q, want 200 %q", status, body, branchInfo)
	}

	if got := h.hitCount("/" + testModule + "/@v/main.info"); got != 1 {
		t.Fatalf("branch .info upstream hits: %d, want 1 (TTL cache hit)", got)
	}
}

// TestCaseEncodedModule verifies the protocol's case encoding end to
// end: the request path is case-encoded, the upstream is addressed with
// the canonical (still case-encoded) key, and the checksum database is
// queried with the decoded path.
func TestCaseEncodedModule(t *testing.T) {
	h := newTestHarness(t)

	decoded := "example.com/M"
	encoded := "example.com/!m"
	modBytes := []byte("module example.com/M\n\ngo 1.21\n")

	_, zipHash := buildModuleZip(t, module.Version{Path: decoded, Version: testVersion},
		map[string][]byte{"go.mod": modBytes})
	h.handler.Sumdb = newTestSumdb(t, "", "", func(path, vers string) ([]byte, error) {
		if path != decoded || vers != testVersion {
			t.Errorf("sumdb lookup %s@%s, want %s@%s (decoded path)", path, vers, decoded, testVersion)
		}

		return []byte(fmt.Sprintf("%s %s %s\n%s %s/go.mod %s\n",
			decoded, testVersion, zipHash,
			decoded, testVersion, h1Hash(modBytes))), nil
	})

	key := encoded + "/@v/" + testVersion + ".mod"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(modBytes)
	})

	status, body := h.get(t, "/go/"+key)
	if status != http.StatusOK || !bytes.Equal(body, modBytes) {
		t.Fatalf("GET: status %d body %q, want 200 %q", status, body, modBytes)
	}

	if got := h.hitCount("/" + key); got != 1 {
		t.Fatalf("upstream hits: %d, want 1", got)
	}

	meta, ok := h.stat(t, key)
	if !ok {
		t.Fatal("entry not committed under the case-encoded key")
	}

	if meta.ContentHash != h1Hash(modBytes) {
		t.Errorf("ContentHash %q, want %q", meta.ContentHash, h1Hash(modBytes))
	}
}

// TestSingleflightDedup verifies concurrent cache misses for the same
// immutable key collapse onto one upstream fetch.
func TestSingleflightDedup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		key := testModule + "/@v/" + testVersion + ".mod"
		firstArrived := make(chan struct{})
		release := make(chan struct{})

		h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
			close(firstArrived)
			<-release

			_, _ = w.Write(testModBytes)
		})

		const n = 3
		results := make(chan int, n)
		bodies := make(chan []byte, n)

		for range n {
			go func() {
				status, body := h.get(t, "/go/"+key)
				results <- status
				bodies <- body
			}()
		}

		<-firstArrived
		// Let the other requests pile up on the singleflight group before
		// the fetch completes.
		synctest.Wait()
		close(release)

		for i := range n {
			if status := <-results; status != http.StatusOK {
				t.Fatalf("concurrent GET %d: status %d, want 200", i, status)
			}

			if body := <-bodies; !bytes.Equal(body, testModBytes) {
				t.Fatalf("concurrent GET %d: body %q, want %q", i, body, testModBytes)
			}
		}

		if got := h.hitCount("/" + key); got != 1 {
			t.Fatalf("upstream hits: %d, want 1 (singleflight dedup)", got)
		}
	})
}

// TestSharedFetchOutlivesItsClient: a client that hangs up while its
// fetch is shared with another must not fail the other one
// (gitlab.com/zygoon/pkgproxy#32).
func TestSharedFetchOutlivesItsClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		key := testModule + "/@v/" + testVersion + ".mod"
		started := make(chan struct{})
		release := make(chan struct{})

		h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-release

			_, _ = w.Write(testModBytes)
		})

		ctx, cancel := context.WithCancel(t.Context())

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.proxy.URL+"/go/"+key, nil)
		if err != nil {
			t.Fatal(err)
		}

		go func() {
			if resp, err := h.client.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}()

		<-started

		type result struct {
			status int
			body   []byte
		}

		waiter := make(chan result, 1)

		go func() {
			status, body := h.get(t, "/go/"+key)
			waiter <- result{status, body}
		}()

		// Let the second request join the fetch, then hang up the first and
		// let the proxy notice before the upstream answers.
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(release)

		if got := <-waiter; got.status != http.StatusOK || !bytes.Equal(got.body, testModBytes) {
			t.Errorf("waiter got %d %q, want 200 %q", got.status, got.body, testModBytes)
		}

		if got := h.hitCount("/" + key); got != 1 {
			t.Errorf("upstream hits: %d, want 1 (shared)", got)
		}
	})
}

// TestMethodNotAllowed verifies methods beyond GET/HEAD get a 405 with
// an Allow header — the protocol defines no other methods.
func TestMethodNotAllowed(t *testing.T) {
	h := newTestHarness(t)

	resp := h.do(t, http.MethodPost, "/go/"+testModule+"/@v/"+testVersion+".mod")
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST: status %d, want 405", resp.StatusCode)
	}

	if allow := resp.Header.Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow %q, want \"GET, HEAD\"", allow)
	}
}

// TestHead verifies HEAD is served like GET minus the body, with the
// same Content-Length.
func TestHead(t *testing.T) {
	h := newTestHarness(t)

	key := testModule + "/@v/" + testVersion + ".mod"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(testModBytes)
	})

	resp := h.do(t, http.MethodHead, "/go/"+key)
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD: status %d, want 200", resp.StatusCode)
	}

	body, _ := io.ReadAll(resp.Body)
	if len(body) != 0 {
		t.Errorf("HEAD body has %d bytes, want 0", len(body))
	}

	if cl := resp.Header.Get("Content-Length"); cl != fmt.Sprint(len(testModBytes)) {
		t.Errorf("Content-Length %q, want %d", cl, len(testModBytes))
	}

	// The fetch is cached, so a following GET is a hit.
	if got := h.hitCount("/" + key); got != 1 {
		t.Fatalf("upstream hits: %d, want 1", got)
	}
}

// TestBadPaths verifies paths that match no protocol shape get a 404
// without touching upstream.
func TestBadPaths(t *testing.T) {
	h := newTestHarness(t)

	for _, path := range []string{
		"/go/",
		"/go/" + testModule,
		"/go/" + testModule + "/@v/",
		"/go/" + testModule + "/@v/v1.0.0.tar",
		"/go/" + testModule + "/@v/.mod", // empty version
		"/go/no-dot-module/@v/list",
	} {
		if status, _ := h.get(t, path); status != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, status)
		}
	}

	if got := h.hitCount("/" + testModule + "/@v/list"); got != 0 {
		t.Errorf("upstream was contacted for bad paths: %d hits", got)
	}
}

// TestStatsRecorded verifies the handler records hit/fetch counts for
// internal/statsapi to report.
func TestStatsRecorded(t *testing.T) {
	h := newTestHarness(t)

	rec, err := stats.Open(filepath.Join(t.TempDir(), "stats.json"), discardLogger())
	if err != nil {
		t.Fatal(err)
	}

	h.handler.Stats = rec

	key := testModule + "/@v/" + testVersion + ".mod"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(testModBytes)
	})

	if status, _ := h.get(t, "/go/"+key); status != http.StatusOK {
		t.Fatalf("first GET: status %d, want 200", status)
	}

	if status, _ := h.get(t, "/go/"+key); status != http.StatusOK {
		t.Fatalf("second GET: status %d, want 200", status)
	}

	entries := rec.TopByBytesSaved(0)
	if len(entries) != 1 {
		t.Fatalf("TopByBytesSaved: %d entries, want 1", len(entries))
	}

	e := entries[0]
	if e.Key != key {
		t.Errorf("key %q, want %q", e.Key, key)
	}

	if e.Fetches != 1 {
		t.Errorf("Fetches %d, want 1", e.Fetches)
	}

	if e.Hits != 1 {
		t.Errorf("Hits %d, want 1", e.Hits)
	}

	if e.SizeBytes != int64(len(testModBytes)) {
		t.Errorf("SizeBytes %d, want %d", e.SizeBytes, len(testModBytes))
	}

	if e.BytesSaved != int64(len(testModBytes)) {
		t.Errorf("BytesSaved %d, want %d", e.BytesSaved, len(testModBytes))
	}
}

// discardLogger returns a logger that drops everything, so test output
// stays clean of expected diagnostic events.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// TestNewSumdbClient verifies the constructor's contract: "off" yields
// a nil client, sum.golang.org yields a client, anything else is an
// error, and a missing cache dir is an error.
func TestNewSumdbClient(t *testing.T) {
	logger := discardLogger()

	c, err := NewSumdbClient("off", "", nil, logger)
	if err != nil {
		t.Fatalf("off: %v", err)
	}

	if c != nil {
		t.Fatal("off: expected a nil client")
	}

	if _, err := NewSumdbClient("evil.example", t.TempDir(), nil, logger); err == nil {
		t.Fatal("unsupported database name was accepted")
	}

	if _, err := NewSumdbClient("sum.golang.org", "", nil, logger); err == nil {
		t.Fatal("an empty cache dir was accepted")
	}

	c, err = NewSumdbClient("sum.golang.org", t.TempDir(), nil, logger)
	if err != nil {
		t.Fatalf("sum.golang.org: %v", err)
	}

	if c == nil {
		t.Fatal("sum.golang.org: expected a non-nil client")
	}
}

// TestSumdbClientOps verifies the production checksum database client's
// file operations: the embedded key, tree-head bootstrapping,
// compare-and-swap config writes, and empty-cache-file handling.
func TestSumdbClientOps(t *testing.T) {
	dir := t.TempDir()
	ops := &sumdbClientOps{
		key:       "some+key+here",
		name:      "sum.golang.org",
		base:      "https://sum.golang.org",
		configDir: filepath.Join(dir, "config"),
		cacheDir:  filepath.Join(dir, "cache"),
		client:    &http.Client{},
		logger:    discardLogger(),
	}

	key, err := ops.ReadConfig("key")
	if err != nil || string(key) != "some+key+here" {
		t.Fatalf("ReadConfig(key) = %q, %v; want the embedded key", key, err)
	}

	// A missing tree head bootstraps as empty, not an error.
	latest, err := ops.ReadConfig("sum.golang.org/latest")
	if err != nil || len(latest) != 0 {
		t.Fatalf("ReadConfig(latest) = %q, %v; want empty, nil", latest, err)
	}

	if err := ops.WriteConfig("sum.golang.org/latest", nil, []byte("head-1")); err != nil {
		t.Fatalf("WriteConfig(new): %v", err)
	}

	if latest, _ = ops.ReadConfig("sum.golang.org/latest"); string(latest) != "head-1" {
		t.Fatalf("ReadConfig(latest) = %q, want head-1", latest)
	}

	// A stale expectation is a write conflict.
	if err := ops.WriteConfig("sum.golang.org/latest", []byte("head-0"), []byte("head-2")); !errors.Is(err, sumdb.ErrWriteConflict) {
		t.Fatalf("WriteConfig(stale old) err = %v, want ErrWriteConflict", err)
	}

	// The matching expectation succeeds.
	if err := ops.WriteConfig("sum.golang.org/latest", []byte("head-1"), []byte("head-2")); err != nil {
		t.Fatalf("WriteConfig(matching old): %v", err)
	}

	// The key file is never writable.
	if err := ops.WriteConfig("key", nil, []byte("x")); err == nil {
		t.Fatal("WriteConfig(key) succeeded, want an error")
	}

	// Missing cache files read as not-exist...
	if _, err := ops.ReadCache("sum.golang.org/lookup/x"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReadCache(missing) err = %v, want ErrNotExist", err)
	}

	// ...and written files round-trip.
	ops.WriteCache("sum.golang.org/lookup/x", []byte("cached"))
	data, err := ops.ReadCache("sum.golang.org/lookup/x")

	if err != nil || string(data) != "cached" {
		t.Fatalf("ReadCache(written) = %q, %v; want cached, nil", data, err)
	}

	// An empty cache file is a partial write and reads as not-exist.
	emptyPath := filepath.Join(ops.cacheDir, "empty")
	if err := os.MkdirAll(filepath.Dir(emptyPath), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := ops.ReadCache("empty"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReadCache(empty) err = %v, want ErrNotExist", err)
	}
}

// TestStaleServedWhenUpstreamStalls: a revalidation that does not finish
// within RevalidateWait is answered from the stale entry, and the other
// entries the same upstream serves are then answered from the cache
// without asking it again until UpstreamRetryInterval has passed
// (gitlab.com/zygoon/pkgproxy#37).
func TestStaleServedWhenUpstreamStalls(t *testing.T) {
	h := newTestHarness(t)

	var (
		stalling atomic.Bool
		now      atomic.Int64
	)

	unblock := make(chan struct{})
	// Runs before the harness closes its servers.
	t.Cleanup(func() { close(unblock) })

	listKey := testModule + "/@v/list"
	latestKey := testModule + "/@latest"

	bodies := map[string][]byte{listKey: []byte("v1.0.0\n"), latestKey: []byte(`{"Version":"v1.0.0"}`)}

	for key, body := range bodies {
		h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
			if stalling.Load() {
				select {
				case <-unblock:
				case <-r.Context().Done():
				}

				return
			}

			_, _ = w.Write(body)
		})
	}

	now.Store(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano())

	h.handler.Now = func() time.Time { return time.Unix(0, now.Load()) }
	h.handler.RevalidateTTL = time.Minute
	h.handler.RevalidateWait = 50 * time.Millisecond
	h.handler.UpstreamRetryInterval = 5 * time.Minute

	for key, body := range bodies {
		if status, got := h.get(t, "/go/"+key); status != http.StatusOK || !bytes.Equal(got, body) {
			t.Fatalf("first GET %s: status %d body %q", key, status, got)
		}
	}

	stalling.Store(true)
	now.Add(int64(2 * time.Minute))

	start := time.Now()

	if status, got := h.get(t, "/go/"+listKey); status != http.StatusOK || !bytes.Equal(got, bodies[listKey]) {
		t.Errorf("stalled revalidation: status %d body %q, want the stale entry", status, got)
	}

	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("stalled revalidation took %v, want about RevalidateWait", d)
	}

	if status, got := h.get(t, "/go/"+latestKey); status != http.StatusOK || !bytes.Equal(got, bodies[latestKey]) {
		t.Errorf("upstream failing: status %d body %q, want the stale entry", status, got)
	}

	if n := h.hitCount("/" + latestKey); n != 1 {
		t.Errorf("upstream hits for @latest = %d, want 1 (a failing upstream is not asked again)", n)
	}
}

// TestCachedEntryServedLikeOtherSides: a cached entry is served the way
// every other side serves one (httprange.ServeObject): with Last-Modified
// and Accept-Ranges, honouring Range (gitlab.com/zygoon/pkgproxy#38).
func TestCachedEntryServedLikeOtherSides(t *testing.T) {
	h := newTestHarness(t)

	key := testModule + "/@v/list"
	h.handleCounting("/"+key, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("v1.0.0\nv1.1.0\n"))
	})

	if status, _ := h.get(t, "/go/"+key); status != http.StatusOK {
		t.Fatalf("first GET: status %d", status)
	}

	req, err := http.NewRequest(http.MethodGet, h.proxy.URL+"/go/"+key, nil)
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Range", "bytes=7-")

	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	if resp.StatusCode != http.StatusPartialContent || string(body) != "v1.1.0\n" {
		t.Errorf("Range on a hit: status %d body %q, want 206 %q", resp.StatusCode, body, "v1.1.0\n")
	}

	if resp.Header.Get("Last-Modified") == "" || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Errorf("headers = %v, want Last-Modified and Accept-Ranges: bytes", resp.Header)
	}
}
