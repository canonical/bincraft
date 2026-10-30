// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// fakeRegistry is a registry that demands a Bearer token from a token
// service on the same server, like Docker Hub does.
type fakeRegistry struct {
	srv         *httptest.Server
	tokenCalls  atomic.Int32
	regCalls    atomic.Int32
	expiresIn   int
	lastScope   atomic.Value
	lastService atomic.Value
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	t.Helper()

	f := &fakeRegistry{expiresIn: 300}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		f.tokenCalls.Add(1)
		f.lastScope.Store(r.URL.Query().Get("scope"))
		f.lastService.Store(r.URL.Query().Get("service"))
		_, _ = w.Write([]byte(`{"token":"tok` + strconv.Itoa(int(f.tokenCalls.Load())) + `","expires_in":` + strconv.Itoa(f.expiresIn) + `}`))
	})
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, r *http.Request) {
		f.regCalls.Add(1)

		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+f.srv.URL+`/token",service="fake.registry",scope="repository:library/x:pull"`)
			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		_, _ = w.Write([]byte(r.Header.Get("Authorization")))
	})

	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)

	return f
}

func (f *fakeRegistry) handler(t *testing.T) *Handler {
	t.Helper()

	u, err := url.Parse(f.srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	return &Handler{Upstream: u}
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()

	defer func() { _ = resp.Body.Close() }()

	buf := make([]byte, 256)
	n, _ := resp.Body.Read(buf)

	return string(buf[:n])
}

func TestUpstreamDoAnswersBearerChallengeAndCachesToken(t *testing.T) {
	f := newFakeRegistry(t)
	h := f.handler(t)
	ctx := t.Context()

	resp, err := h.upstreamDo(ctx, http.MethodGet, "library/x", "/v2/library/x/manifests/latest", nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := readBody(t, resp); resp.StatusCode != http.StatusOK || got != "Bearer tok1" {
		t.Fatalf("first request = %d %q, want 200 \"Bearer tok1\"", resp.StatusCode, got)
	}

	if f.lastScope.Load() != "repository:library/x:pull" || f.lastService.Load() != "fake.registry" {
		t.Errorf("token request scope=%v service=%v", f.lastScope.Load(), f.lastService.Load())
	}

	// Second request reuses the cached token: no new token fetch and no
	// 401 round trip.
	before := f.regCalls.Load()

	resp, err = h.upstreamDo(ctx, http.MethodGet, "library/x", "/v2/library/x/blobs/sha256:"+testHex, nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := readBody(t, resp); got != "Bearer tok1" {
		t.Errorf("second request auth = %q, want the cached token", got)
	}

	if f.tokenCalls.Load() != 1 || f.regCalls.Load() != before+1 {
		t.Errorf("tokenCalls=%d regCalls delta=%d, want 1 and 1", f.tokenCalls.Load(), f.regCalls.Load()-before)
	}
}

func TestUpstreamDoRefetchesExpiredToken(t *testing.T) {
	f := newFakeRegistry(t)
	f.expiresIn = 100

	h := f.handler(t)
	now := time.Now()
	h.Now = func() time.Time { return now }

	for range 2 {
		resp, err := h.upstreamDo(t.Context(), http.MethodGet, "library/x", "/v2/library/x/manifests/latest", nil)
		if err != nil {
			t.Fatal(err)
		}

		_ = readBody(t, resp)
		now = now.Add(2 * time.Minute)
	}

	if got := f.tokenCalls.Load(); got != 2 {
		t.Errorf("tokenCalls = %d, want 2 (the first token expired)", got)
	}
}

func TestUpstreamDoTokenServiceFailure(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusForbidden)
	}))
	defer tokenSrv.Close()

	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+tokenSrv.URL+`"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer reg.Close()

	u, _ := url.Parse(reg.URL)
	h := &Handler{Upstream: u}

	if _, err := h.upstreamDo(t.Context(), http.MethodGet, "x", "/v2/x/manifests/latest", nil); err == nil {
		t.Error("upstreamDo succeeded despite the token service refusing")
	}
}

func TestUpstreamDoRelaysNonBearerUnauthorized(t *testing.T) {
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer reg.Close()

	u, _ := url.Parse(reg.URL)

	resp, err := (&Handler{Upstream: u}).upstreamDo(t.Context(), http.MethodGet, "x", "/v2/x/manifests/latest", nil)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want the upstream's 401", resp.StatusCode)
	}
}

func TestParseBearerChallenge(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want bearerChallenge
		ok   bool
	}{
		{[]string{`Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/ubuntu:pull"`},
			bearerChallenge{"https://auth.docker.io/token", "registry.docker.io", "repository:library/ubuntu:pull"}, true},
		{[]string{`Basic realm="x"`, `Bearer realm="r", scope="repository:a/b:pull,push"`},
			bearerChallenge{"r", "", "repository:a/b:pull,push"}, true},
		{[]string{`Bearer realm=unquoted,service=s`}, bearerChallenge{"unquoted", "s", ""}, true},
		{[]string{`Bearer service="s"`}, bearerChallenge{}, false},
		{[]string{`Basic realm="x"`}, bearerChallenge{}, false},
		{nil, bearerChallenge{}, false},
	} {
		got, ok := parseBearerChallenge(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("parseBearerChallenge(%q) = %+v, %v; want %+v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
