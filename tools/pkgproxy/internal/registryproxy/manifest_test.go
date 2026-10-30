// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

const (
	ociManifestType = "application/vnd.oci.image.manifest.v1+json"
	testManifest    = `{"schemaVersion":2,"mediaType":"` + ociManifestType + `"}`
)

func digestOf(data string) string {
	sum := sha256.Sum256([]byte(data))

	return sha256Prefix + hex.EncodeToString(sum[:])
}

// manifestRegistry is an anonymous registry serving one manifest, by
// digest and by tag.
type manifestRegistry struct {
	srv   *httptest.Server
	calls atomic.Int32
	body  atomic.Value // string served
	// announced overrides the Docker-Content-Digest header when set.
	announced atomic.Value
	// lax serves the manifest for any digest, like a registry whose
	// content does not match what it is asked for.
	lax atomic.Bool
	// heads and gets count requests by method; status, when non-zero,
	// is answered to every request instead of the manifest.
	heads, gets atomic.Int32
	status      atomic.Int32
	// lastAccept is the Accept header of the latest request.
	lastAccept atomic.Value
	// noContentType leaves out the Content-Type header.
	noContentType atomic.Bool
	// headNoDigest leaves out Docker-Content-Digest from HEAD responses.
	headNoDigest atomic.Bool
}

func newManifestRegistry(t *testing.T, body string) *manifestRegistry {
	t.Helper()

	m := &manifestRegistry{}
	m.body.Store(body)

	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.calls.Add(1)

		if r.Method == http.MethodHead {
			m.heads.Add(1)
		} else {
			m.gets.Add(1)
		}

		m.lastAccept.Store(r.Header.Get("Accept"))

		if st := int(m.status.Load()); st != 0 {
			w.WriteHeader(st)

			return
		}

		cur := m.body.Load().(string)

		switch {
		case r.URL.Path == "/v2/library/x/manifests/latest",
			r.URL.Path == "/v2/library/x/manifests/"+digestOf(cur),
			m.lax.Load():
		default:
			http.NotFound(w, r)

			return
		}

		if m.noContentType.Load() {
			w.Header()["Content-Type"] = nil // no sniffing either
		} else {
			w.Header().Set("Content-Type", ociManifestType)
		}

		switch a, ok := m.announced.Load().(string); {
		case r.Method == http.MethodHead && m.headNoDigest.Load():
		case ok:
			w.Header().Set("Docker-Content-Digest", a)
		default:
			w.Header().Set("Docker-Content-Digest", digestOf(cur))
		}

		_, _ = io.WriteString(w, cur)
	}))
	t.Cleanup(m.srv.Close)

	return m
}

func (m *manifestRegistry) handler(t *testing.T) *Handler {
	t.Helper()

	u, err := url.Parse(m.srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	return &Handler{Store: memstore.New(), Upstream: u}
}

func get(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))

	return rec
}

func TestManifestByDigestIsFetchedOnceAndServedFromCache(t *testing.T) {
	reg := newManifestRegistry(t, testManifest)
	h := reg.handler(t)
	digest := digestOf(testManifest)

	for i := range 2 {
		rec := get(h, http.MethodGet, "/v2/library/x/manifests/"+digest)
		if rec.Code != http.StatusOK || rec.Body.String() != testManifest {
			t.Fatalf("request %d = %d %q", i, rec.Code, rec.Body.String())
		}

		if got := rec.Header().Get("Content-Type"); got != ociManifestType {
			t.Errorf("request %d Content-Type = %q", i, got)
		}

		if got := rec.Header().Get("Docker-Content-Digest"); got != digest {
			t.Errorf("request %d Docker-Content-Digest = %q", i, got)
		}
	}

	if got := reg.calls.Load(); got != 1 {
		t.Errorf("upstream calls = %d, want 1", got)
	}
}

func TestManifestCacheIsSharedAcrossRepositories(t *testing.T) {
	reg := newManifestRegistry(t, testManifest)
	h := reg.handler(t)
	digest := digestOf(testManifest)

	get(h, http.MethodGet, "/v2/library/x/manifests/"+digest)

	// Another repository asking for the same digest is a cache hit: the
	// digest fully determines the content.
	rec := get(h, http.MethodGet, "/v2/other/y/manifests/"+digest)
	if rec.Code != http.StatusOK || reg.calls.Load() != 1 {
		t.Errorf("got %d after %d upstream calls, want a cache hit", rec.Code, reg.calls.Load())
	}
}

func TestManifestWithoutContentTypeIsServedWithItsMediaType(t *testing.T) {
	reg := newManifestRegistry(t, testManifest)
	reg.noContentType.Store(true)

	h := reg.handler(t)

	for i := range 2 {
		rec := get(h, http.MethodGet, "/v2/library/x/manifests/"+digestOf(testManifest))
		if got := rec.Header().Get("Content-Type"); rec.Code != http.StatusOK || got != ociManifestType {
			t.Errorf("request %d = %d, Content-Type %q, want %q", i, rec.Code, got, ociManifestType)
		}
	}
}

func TestManifestHeadHasNoBody(t *testing.T) {
	reg := newManifestRegistry(t, testManifest)
	rec := get(reg.handler(t), http.MethodHead, "/v2/library/x/manifests/"+digestOf(testManifest))

	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD = %d with %d body bytes", rec.Code, rec.Body.Len())
	}

	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(testManifest)) {
		t.Errorf("Content-Length = %q", got)
	}
}

func TestManifestUnknownIs404(t *testing.T) {
	reg := newManifestRegistry(t, testManifest)
	rec := get(reg.handler(t), http.MethodGet, "/v2/library/x/manifests/"+digestOf("something else"))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestManifestWithWrongContentIsRefused(t *testing.T) {
	reg := newManifestRegistry(t, testManifest)
	h := reg.handler(t)
	digest := digestOf(testManifest)

	// The registry serves different bytes than the digest names.
	reg.body.Store(testManifest + " ")
	reg.announced.Store(digest)
	reg.lax.Store(true)

	rec := get(h, http.MethodGet, "/v2/library/x/manifests/"+digest)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}

	// And nothing got cached.
	if _, ok := h.cachedManifest(t.Context(), digest); ok {
		t.Error("tampered manifest was cached")
	}
}
