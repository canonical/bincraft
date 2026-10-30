// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"crypto/sha256"
	"crypto/sha3"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/cachekey"
	"gitlab.com/zygoon/pkgproxy/internal/gomodproxy"
	"gitlab.com/zygoon/pkgproxy/internal/index"
	"gitlab.com/zygoon/pkgproxy/internal/lxdindex"
	"gitlab.com/zygoon/pkgproxy/internal/lxdproxy"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/origin"
	"gitlab.com/zygoon/pkgproxy/internal/proxy"
	"gitlab.com/zygoon/pkgproxy/internal/registryproxy"
	"gitlab.com/zygoon/pkgproxy/internal/snap"
	"gitlab.com/zygoon/pkgproxy/internal/snapproxy"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// offlineHarness is every side of pkgproxy, wired behind the gateway the
// way cmd/pkgproxy wires them, each fetching from its own fake upstream
// through the same offline.Switch. Every upstream counts its requests, so
// a test can assert what offline mode is for: that none were made.
//
// http.DefaultTransport is replaced for the test by one that fails it on
// any use, so a side that reached upstream around its Transport (a nil
// client defaulting to http.DefaultClient, say) is caught, not just one
// that was refused.
type offlineHarness struct {
	t     *testing.T
	sw    *offline.Switch
	gw    http.Handler
	clock *fakeClock
	hits  atomic.Int64

	// snapDown makes the snap store answer 503 to info requests, as a
	// failing store does.
	snapDown atomic.Bool

	// upstreams' content, by side.
	apt, snap, gomod, registry, lxd *http.ServeMux
	snapSrv                         *httptest.Server
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}

type failTransport struct{ t *testing.T }

func (f failTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f.t.Errorf("http.DefaultTransport used for %s %s: a side reached upstream around its own Transport", req.Method, req.URL)

	return nil, io.ErrUnexpectedEOF
}

// newOfflineHarness replaces the process-global http.DefaultTransport, so
// a test that uses it (or anything else touching the default transport)
// must not call t.Parallel.
func newOfflineHarness(t *testing.T) *offlineHarness {
	t.Helper()

	orig := http.DefaultTransport
	http.DefaultTransport = failTransport{t}

	t.Cleanup(func() { http.DefaultTransport = orig })

	h := &offlineHarness{
		t:     t,
		sw:    new(offline.Switch),
		clock: &fakeClock{now: time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)},
	}

	upstream := func() (*http.ServeMux, http.RoundTripper, *httptest.Server) {
		mux := http.NewServeMux()
		srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.hits.Add(1)
			mux.ServeHTTP(w, r)
		}))

		return mux, h.sw.Transport(srv.Client().Transport), srv
	}

	var (
		aptTransport, snapTransport, goTransport, registryTransport, lxdTransport http.RoundTripper
		goSrv, registrySrv, lxdSrv                                                *httptest.Server
	)

	h.apt, aptTransport, _ = upstream()
	h.snap, snapTransport, h.snapSrv = upstream()
	h.gomod, goTransport, goSrv = upstream()
	h.registry, registryTransport, registrySrv = upstream()
	h.lxd, lxdTransport, lxdSrv = upstream()

	mustURL := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}

		return u
	}

	aptHandler := &proxy.Handler{
		Resolver: cachekey.PathResolver{},
		Store:    memstore.New(),
		Origin:   origin.NewHTTPFetcher(&http.Client{Transport: aptTransport}),
		Index:    index.NewStore(),
		Dial:     h.sw.Dial(nil),
		Offline:  h.sw,
		Now:      h.clock.Now,
	}

	h.gw = offline.Middleware(h.sw, &Handler{
		Apt: aptHandler,
		Snap: offline.MiddlewareAnswer(h.sw, &snapproxy.Handler{
			Store: memstore.New(), StoreURL: mustURL(h.snapSrv.URL), Transport: snapTransport,
			Offline: h.sw, Now: h.clock.Now,
		}, snapproxy.RefusedAnswer),
		Go: &gomodproxy.Handler{
			Store: memstore.New(), Upstream: mustURL(goSrv.URL), BasePath: "/go", Transport: goTransport,
			Offline: h.sw, Now: h.clock.Now,
		},
		GoBasePath: "/go",
		Lxd: &lxdproxy.Handler{
			Store: memstore.New(), Remotes: map[string]*url.URL{"images": mustURL(lxdSrv.URL)}, BasePath: "/lxd",
			Lookup: lxdindex.NewStore(), Transport: lxdTransport, Offline: h.sw, Now: h.clock.Now,
		},
		LxdBasePath: "/lxd",
		Docker: &registryproxy.Handler{
			Store: memstore.New(), Upstream: mustURL(registrySrv.URL), Transport: registryTransport,
			Offline: h.sw, Now: h.clock.Now,
		},
	})

	return h
}

// get sends one request through the gateway and returns the response.
func (h *offlineHarness) get(method, target string, headers map[string]string, body string) *httptest.ResponseRecorder {
	h.t.Helper()

	req := httptest.NewRequest(method, target, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	rec := httptest.NewRecorder()
	h.gw.ServeHTTP(rec, req)

	return rec
}

func sha384Hex(s string) string {
	h := sha3.New384()
	_, _ = io.WriteString(h, s)

	return hex.EncodeToString(h.Sum(nil))
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))

	return hex.EncodeToString(sum[:])
}

// content of the fake upstreams.
const (
	aptRelease  = "Origin: Test\nSuite: stable\n"
	aptDeb      = "not really a deb"
	snapInfo    = `{"channel-map":[],"name":"hello","snap-id":"abc"}`
	snapBlob    = "not really a snap"
	snapFind    = `{"results":[{"name":"hello","revision":{"revision":1,"version":"2.10"},"snap":{"title":"hello"},"snap-id":"helloid"}]}`
	goList      = "v1.0.0\n"
	goInfo      = `{"Version":"v1.0.0","Time":"2026-01-01T00:00:00Z"}`
	registryMan = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","layers":[]}`
	registryBlb = "layer"
	lxdIndex    = `{"format":"index:1.0","index":{"images.example:images":{"path":"streams/v1/images.json","format":"products:1.0"}}}`
	lxdBlob     = "root!"
)

func (h *offlineHarness) populateUpstreams() {
	h.apt.HandleFunc("/debian/dists/stable/InRelease", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Last-Modified", h.clock.Now().UTC().Format(http.TimeFormat))
		_, _ = io.WriteString(w, aptRelease)
	})
	h.apt.HandleFunc("/debian/pool/main/h/hello/hello_1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, aptDeb)
	})

	h.snap.HandleFunc("/v2/snaps/info/hello", func(w http.ResponseWriter, r *http.Request) {
		if h.snapDown.Load() {
			http.Error(w, "overloaded", http.StatusServiceUnavailable)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, snapInfo)
	})
	h.snap.HandleFunc("/v2/snaps/find", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=300")
		_, _ = io.WriteString(w, snapFind)
	})
	h.snap.HandleFunc("/v2/snaps/refresh", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Actions []struct {
				Action      string `json:"action"`
				InstanceKey string `json:"instance-key"`
				Name        string `json:"name"`
			} `json:"actions"`
		}

		_ = json.NewDecoder(r.Body).Decode(&req)

		var results []string

		for _, a := range req.Actions {
			if a.Name != "hello" {
				results = append(results, fmt.Sprintf(`{"result":"error","instance-key":%q,"name":%q,"error":{"code":"name-not-found","message":"nope"}}`, a.InstanceKey, a.Name))

				continue
			}

			results = append(results, fmt.Sprintf(`{"result":%q,"instance-key":%q,"name":"hello","snap-id":"helloid","effective-channel":"latest/stable",`+
				`"snap":{"name":"hello","snap-id":"helloid","revision":1,"download":{"url":%q,"sha3-384":%q,"size":%d}}}`,
				a.Action, a.InstanceKey, h.snapSrv.URL+"/cdn/hello_1.snap", sha384Hex(snapBlob), len(snapBlob)))
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Snap-Store-Version", "107")
		_, _ = fmt.Fprintf(w, `{"results":[%s],"error-list":[]}`, strings.Join(results, ","))
	})
	h.snap.HandleFunc("/v2/assertions/", func(w http.ResponseWriter, r *http.Request) {
		text, ok := h.snapAssertions()[strings.TrimPrefix(r.URL.Path, "/v2/assertions/")]
		if !ok {
			http.NotFound(w, r)

			return
		}

		w.Header().Set("Content-Type", "application/x.ubuntu.assertion")
		_, _ = io.WriteString(w, text)
	})
	h.snap.HandleFunc("/cdn/hello_1.snap", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, snapBlob)
	})

	h.gomod.HandleFunc("/example.com/m/@v/list", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, goList)
	})
	h.gomod.HandleFunc("/example.com/m/@v/v1.0.0.info", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, goInfo)
	})

	dig := "sha256:" + sha256Hex(registryMan)

	h.registry.HandleFunc("/v2/library/x/manifests/", func(w http.ResponseWriter, r *http.Request) {
		if ref := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]; ref != "latest" && ref != dig {
			http.NotFound(w, r)

			return
		}

		w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
		w.Header().Set("Docker-Content-Digest", dig)
		_, _ = io.WriteString(w, registryMan)
	})
	h.registry.HandleFunc("/v2/library/x/blobs/sha256:"+sha256Hex(registryBlb), func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, registryBlb)
	})

	h.lxd.HandleFunc("/streams/v1/index.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, lxdIndex)
	})
	h.lxd.HandleFunc("/streams/v1/images.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"format":"products:1.0","content_id":"images.example:images","products":{"p":{"versions":{"v1":{"items":{"root.squashfs":{"path":"images/p/v1/rootfs.squashfs","sha256":%q,"size":%d,"ftype":"root.squashfs"}}}}}}}`,
			sha256Hex(lxdBlob), len(lxdBlob))
	})
	h.lxd.HandleFunc("/images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, lxdBlob)
	})
}

// cachedRequests is what every side can answer from the cache once it has
// seen the requests: path, expected body.
type cachedRequest struct {
	name, method, target, want string
}

func (h *offlineHarness) cachedRequests(snapBlobPath string) []cachedRequest {
	return []cachedRequest{
		{"apt index", http.MethodGet, "http://deb.example/debian/dists/stable/InRelease", aptRelease},
		{"apt pool", http.MethodGet, "http://deb.example/debian/pool/main/h/hello/hello_1_amd64.deb", aptDeb},
		{"snap info", http.MethodGet, "/v2/snaps/info/hello", snapInfo},
		{"snap blob", http.MethodGet, snapBlobPath, snapBlob},
		{"snap find", http.MethodGet, "/v2/snaps/find?q=hello&fields=title,version", snapFind},
		{"go list", http.MethodGet, "/go/example.com/m/@v/list", goList},
		{"go info", http.MethodGet, "/go/example.com/m/@v/v1.0.0.info", goInfo},
		{"registry manifest by tag", http.MethodGet, "/v2/library/x/manifests/latest", registryMan},
		{"registry manifest by digest", http.MethodGet, "/v2/library/x/manifests/sha256:" + sha256Hex(registryMan), registryMan},
		{"registry blob", http.MethodGet, "/v2/library/x/blobs/sha256:" + sha256Hex(registryBlb), registryBlb},
		{"lxd index", http.MethodGet, "/lxd/images/streams/v1/index.json", lxdIndex},
		{"lxd blob", http.MethodGet, "/lxd/images/images/p/v1/rootfs.squashfs", lxdBlob},
	}
}

// warm makes every side fetch and cache what cachedRequests names, and
// returns the path of the rewritten snap blob URL.
func (h *offlineHarness) warm() string {
	h.t.Helper()

	// The snap blob's URL is learned from a refresh, which is how snapd
	// learns it.
	rec := h.get(http.MethodPost, "/v2/snaps/refresh", nil, snapInstallBody("install-0", "hello"))
	if rec.Code != http.StatusOK {
		h.t.Fatalf("warm refresh: %d %s", rec.Code, rec.Body)
	}

	snapBlobPath := "/v2/download/sha3-384/" + sha384Hex(snapBlob)

	// As snapd does after a download, with the max-format it supports.
	for path := range h.snapAssertions() {
		if rec := h.get(http.MethodGet, "/v2/assertions/"+path+"?max-format=6", nil, ""); rec.Code != http.StatusOK {
			h.t.Fatalf("warm assertion %s: %d %s", path, rec.Code, rec.Body)
		}
	}

	// The lxd blob is only served once its product catalogue was seen.
	for _, p := range []string{"/lxd/images/streams/v1/index.json", "/lxd/images/streams/v1/images.json"} {
		if rec := h.get(http.MethodGet, p, nil, ""); rec.Code != http.StatusOK {
			h.t.Fatalf("warm %s: %d %s", p, rec.Code, rec.Body)
		}
	}

	for _, c := range h.cachedRequests(snapBlobPath) {
		if rec := h.get(c.method, c.target, nil, ""); rec.Code != http.StatusOK || rec.Body.String() != c.want {
			h.t.Fatalf("warm %s: %d %q, want 200 %q", c.name, rec.Code, rec.Body, c.want)
		}
	}

	return snapBlobPath
}

// TestOffline_ServesEverythingCachedWithoutTouchingUpstream is the
// harness's point: after a day has passed, every side answers from the
// cache what it had cached, byte for byte, and not one request reaches an
// upstream — nor does anything use http.DefaultTransport (see
// offlineHarness).
func TestOffline_ServesEverythingCachedWithoutTouchingUpstream(t *testing.T) {
	h := newOfflineHarness(t)
	h.populateUpstreams()
	snapBlobPath := h.warm()

	h.clock.Advance(24 * time.Hour)
	h.sw.Set(true)

	before := h.hits.Load()

	for _, c := range h.cachedRequests(snapBlobPath) {
		rec := h.get(c.method, c.target, nil, "")
		if rec.Code != http.StatusOK || rec.Body.String() != c.want {
			t.Errorf("offline %s: %d %q, want 200 %q", c.name, rec.Code, rec.Body, c.want)
		}
	}

	if got := h.hits.Load() - before; got != 0 {
		t.Errorf("upstream requests while offline = %d, want 0", got)
	}
}

// TestOffline_ControlTheCacheIsRevalidatedWhenOnline shows the previous
// test would fail without offline mode: a day later, the same requests do
// reach upstream to revalidate. Without it the test above proves nothing.
func TestOffline_ControlTheCacheIsRevalidatedWhenOnline(t *testing.T) {
	h := newOfflineHarness(t)
	h.populateUpstreams()
	snapBlobPath := h.warm()

	h.clock.Advance(24 * time.Hour)

	before := h.hits.Load()

	for _, c := range h.cachedRequests(snapBlobPath) {
		_ = h.get(c.method, c.target, nil, "")
	}

	if h.hits.Load() == before {
		t.Error("no request revalidated against upstream a day later while online: the offline test above does not test TTL freezing")
	}
}

func TestOffline_WhatIsNotCachedFailsFastWith503(t *testing.T) {
	h := newOfflineHarness(t)
	h.populateUpstreams()
	h.warm()
	h.sw.Set(true)

	before := h.hits.Load()

	for _, c := range []struct{ name, method, target, body string }{
		{"apt index", http.MethodGet, "http://deb.example/debian/dists/other/InRelease", ""},
		{"apt pool", http.MethodGet, "http://deb.example/debian/pool/main/g/gone/gone_1_amd64.deb", ""},
		{"apt connect", http.MethodConnect, "deb.example:443", ""},
		{"go info", http.MethodGet, "/go/example.com/m/@v/v9.9.9.info", ""},
		{"registry manifest", http.MethodGet, "/v2/library/x/manifests/never-seen", ""},
		{"lxd index", http.MethodGet, "/lxd/images/streams/v1/other.json", ""},
	} {
		rec := h.get(c.method, c.target, nil, c.body)

		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d (%q), want 503", c.name, rec.Code, rec.Body)

			continue
		}

		// No Retry-After: asking again cannot help while offline (#72).
		if rec.Header().Get("Retry-After") != "" || !strings.Contains(rec.Body.String(), "offline") {
			t.Errorf("%s: headers %v body %q, want no Retry-After and an explanation", c.name, rec.Header(), rec.Body)
		}
	}

	if got := h.hits.Load() - before; got != 0 {
		t.Errorf("upstream requests while offline = %d, want 0", got)
	}
}

// TestOffline_SnapdIsAnsweredWithAStatusItDoesNotRetry confirms what is
// refused to snapd is not a 5xx, which it would retry for half a minute,
// and that its body is the store-style error list snapd reads.
func TestOffline_SnapdIsAnsweredWithAStatusItDoesNotRetry(t *testing.T) {
	h := newOfflineHarness(t)
	h.populateUpstreams()
	h.warm()
	h.sw.Set(true)

	before := h.hits.Load()

	for _, target := range []string{"/v2/snaps/info/never-seen", "/v2/snaps/find?q=never-seen&fields=title,version", "/v2/assertions/account/nobody?max-format=0", "/api/v1/snaps/sections"} {
		rec := h.get(http.MethodGet, target, nil, "")

		if rec.Code != http.StatusFailedDependency || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") ||
			!strings.Contains(rec.Body.String(), `"error-list"`) || !strings.Contains(rec.Body.String(), "pkgproxy is offline") ||
			rec.Header().Get("Retry-After") != "" {
			t.Errorf("%s: %d %v %q, want a 424 with a JSON error list that says why, and no Retry-After", target, rec.Code, rec.Header(), rec.Body)
		}
	}

	if got := h.hits.Load() - before; got != 0 {
		t.Errorf("upstream requests while offline = %d, want 0", got)
	}
}

func TestOffline_TurningItOffAgainResumesRevalidating(t *testing.T) {
	h := newOfflineHarness(t)
	h.populateUpstreams()
	h.warm()
	h.clock.Advance(24 * time.Hour)

	h.sw.Set(true)
	_ = h.get(http.MethodGet, "/go/example.com/m/@v/list", nil, "")
	h.sw.Set(false)

	before := h.hits.Load()
	_ = h.get(http.MethodGet, "/go/example.com/m/@v/list", nil, "")

	if h.hits.Load() == before {
		t.Error("online again, the go list was still not revalidated")
	}
}

// TestStoreOverloaded_StopsHammeringAFailingUpstreamAndRecovers is the
// automatic mode's scenario: an upstream starts failing, the proxy keeps
// serving what it has cached, stops sending it requests after a few
// failures, and, once it has had time to recover, probes it and goes back
// to normal.
func TestStoreOverloaded_StopsHammeringAFailingUpstreamAndRecovers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newOfflineHarness(t)
		h.populateUpstreams()
		h.warm()

		h.sw.SetMode(offline.ModeStoreOverloaded)
		h.clock.Advance(24 * time.Hour)
		h.snapDown.Store(true)

		list := func() *httptest.ResponseRecorder {
			return h.get(http.MethodGet, "/v2/snaps/info/hello", nil, "")
		}

		before := h.hits.Load()

		// Every request is answered from the expired entry; the first
		// few still try the upstream.
		for i := range offline.DefaultOpenAfterCount {
			if rec := list(); rec.Code != http.StatusOK || rec.Body.String() != snapInfo {
				t.Fatalf("request %d: %d %q, want the cached info", i, rec.Code, rec.Body)
			}
		}

		if got := h.hits.Load() - before; got != int64(offline.DefaultOpenAfterCount) {
			t.Fatalf("upstream requests while it fails = %d, want %d", got, offline.DefaultOpenAfterCount)
		}

		before = h.hits.Load()

		for range 10 {
			if rec := list(); rec.Code != http.StatusOK || rec.Body.String() != snapInfo {
				t.Fatalf("with the breaker open: %d %q, want the cached info", rec.Code, rec.Body)
			}
		}

		if got := h.hits.Load() - before; got != 0 {
			t.Errorf("upstream requests with the breaker open = %d, want 0", got)
		}

		// What is not cached cannot be answered: a 424 to snapd (a 503 would
		// be retried), not a 502, and still nothing sent.
		rec := h.get(http.MethodGet, "/v2/snaps/info/never-seen", nil, "")
		if rec.Code != http.StatusFailedDependency || rec.Header().Get("Retry-After") == "" {
			t.Errorf("a miss with the breaker open: %d %v, want 424 with Retry-After", rec.Code, rec.Header())
		}

		if got := h.hits.Load() - before; got != 0 {
			t.Errorf("upstream requests for a miss with the breaker open = %d, want 0", got)
		}

		// The upstream recovers; after the wait, one request probes it.
		h.snapDown.Store(false)
		time.Sleep(offline.DefaultMinOpen)

		if rec := list(); rec.Code != http.StatusOK || rec.Body.String() != snapInfo {
			t.Fatalf("probe: %d %q", rec.Code, rec.Body)
		}

		if got := h.hits.Load() - before; got != 1 {
			t.Errorf("upstream requests for the probe = %d, want 1", got)
		}

		if open := h.sw.Upstreams(); len(open) != 0 {
			t.Errorf("breaker still open after the upstream answered: %v", open)
		}
	})
}

// snapAssertions are the assertions that vouch for the snap blob, by the
// path under /v2/assertions/ snapd fetches each from.
func (h *offlineHarness) snapAssertions() map[string]string {
	key, err := snap.SnapRevisionKey(sha384Hex(snapBlob))
	if err != nil {
		h.t.Fatal(err)
	}

	return map[string]string{
		"snap-revision/" + key:        "type: snap-revision\nsnap-sha3-384: " + key + "\nsnap-id: helloid\nsnap-revision: 1\ndeveloper-id: dev\nsign-key-sha3-384: storekey\n\nAAAA",
		"snap-declaration/16/helloid": "type: snap-declaration\nseries: 16\nsnap-id: helloid\npublisher-id: dev\nsign-key-sha3-384: storekey\n\nBBBB",
		"account/dev":                 "type: account\naccount-id: dev\nsign-key-sha3-384: storekey\n\nCCCC",
		"account-key/storekey":        "type: account-key\naccount-id: canonical\npublic-key-sha3-384: storekey\nsign-key-sha3-384: -CvQKAwRQ5h3Ffn10FILJoEZUXOv6km9FwA80-Rcj-f-6jadQ89VRswHNiEB9Lxk\n\nDDDD",
	}
}

func snapInstallBody(instanceKey, name string) string {
	return fmt.Sprintf(`{"context":[],"actions":[{"action":"install","instance-key":%q,"name":%q,"channel":"stable","epoch":null}],`+
		`"fields":["download","revision","snap-id"],"assertion-max-formats":{"snap-revision":6}}`, instanceKey, name)
}

// TestOffline_SnapInstallIsAnsweredFromTheRecord is what the snap side
// does offline that it could not: a snap installed once through the proxy
// is installed again, its refresh answered from the record and its blob
// from the cache, with no request upstream.
func TestOffline_SnapInstallIsAnsweredFromTheRecord(t *testing.T) {
	h := newOfflineHarness(t)
	h.populateUpstreams()
	snapBlobPath := h.warm()

	h.clock.Advance(24 * time.Hour)
	h.sw.Set(true)

	before := h.hits.Load()

	rec := h.get(http.MethodPost, "/v2/snaps/refresh", map[string]string{"Snap-Device-Series": "16"}, snapInstallBody("install-3", "hello"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"instance-key":"install-3"`) || !strings.Contains(rec.Body.String(), snapBlobPath) {
		t.Fatalf("refresh offline: %d %s, want the recorded install pointing at the cached blob", rec.Code, rec.Body)
	}

	if blob := h.get(http.MethodGet, snapBlobPath, nil, ""); blob.Code != http.StatusOK || blob.Body.String() != snapBlob {
		t.Errorf("blob offline: %d %q", blob.Code, blob.Body)
	}

	rec = h.get(http.MethodPost, "/v2/snaps/refresh", nil, snapInstallBody("install-0", "never-seen"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"code":"pkgproxy-offline"`) {
		t.Errorf("an unknown snap: %d %s, want an error result of its own", rec.Code, rec.Body)
	}

	if got := h.hits.Load() - before; got != 0 {
		t.Errorf("upstream requests while offline = %d, want 0", got)
	}
}
