// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package statsapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
)

func newTestRecorder(t *testing.T) *stats.Recorder {
	t.Helper()

	r, err := stats.Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatalf("stats.Open() error = %v", err)
	}

	return r
}

func TestServeStats_ReturnsJSONArrayAcrossAllTypes(t *testing.T) {
	r := newTestRecorder(t)
	r.RecordSnapBlobServe("hash1", 100, 100, false)
	r.RecordSnapBlobServe("hash1", 100, 100, true)
	r.AssociateSnap("hash1", "hello-world", 1)
	r.RecordAptServe("pkg", 10, 10, false)
	r.RecordAptServe("pkg", 10, 10, true)

	h := &Handler{Recorder: r}

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/pkgproxy/v1/stats", nil))

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", resp.Code, resp.Body.String())
	}

	if ct := resp.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var entries []stats.Entry
	if err := json.Unmarshal(resp.Body.Bytes(), &entries); err != nil {
		t.Fatalf("decode response: %v; body: %s", err, resp.Body.String())
	}

	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want 2 (one snap, one apt)", entries)
	}

	var sawSnap, sawApt bool

	for _, e := range entries {
		switch {
		case e.Type == stats.TypeSnap && e.Key == "hello-world":
			sawSnap = true
		case e.Type == stats.TypeApt && e.Key == "pkg":
			sawApt = true
		}
	}

	if !sawSnap || !sawApt {
		t.Errorf("entries = %+v, want a snap entry and an apt entry", entries)
	}
}

func TestServeStats_EmptyIsJSONArrayNotNull(t *testing.T) {
	h := &Handler{Recorder: newTestRecorder(t)}

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/pkgproxy/v1/stats", nil))

	if got := resp.Body.String(); got != "[]\n" {
		t.Errorf("body = %q, want \"[]\\n\" (empty JSON array, not null)", got)
	}
}

func TestServeStats_DefaultAndExplicitLimit(t *testing.T) {
	r := newTestRecorder(t)
	for _, key := range []string{"a", "b", "c"} {
		r.RecordAptServe(key, 10, 10, false)
		r.RecordAptServe(key, 10, 10, true)
	}

	h := &Handler{Recorder: r}

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/pkgproxy/v1/stats?limit=2", nil))

	var entries []stats.Entry
	if err := json.Unmarshal(resp.Body.Bytes(), &entries); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if len(entries) != 2 {
		t.Errorf("len(entries) = %d, want 2 (?limit=2)", len(entries))
	}
}

func TestServeStats_SinceReturnsWindowedReport(t *testing.T) {
	r := newTestRecorder(t)
	r.RecordAptServe("k", 10, 10, false)
	r.RecordAptServe("k", 10, 10, true)

	h := &Handler{Recorder: r}

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/pkgproxy/v1/stats?since=0", nil))

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", resp.Code, resp.Body.String())
	}

	var report SinceReport
	if err := json.Unmarshal(resp.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode response: %v; body: %s", err, resp.Body.String())
	}

	if len(report.Entries) != 1 || report.Entries[0].Hits != 1 {
		t.Errorf("report.Entries = %+v, want one entry with Hits=1", report.Entries)
	}

	if report.Since.IsZero() {
		t.Errorf("report.Since is zero, want the clamped ladder horizon (since=0 predates it)")
	}
}

func TestServeStats_InvalidSinceIs400(t *testing.T) {
	h := &Handler{Recorder: newTestRecorder(t)}

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/pkgproxy/v1/stats?since=not-a-number", nil))

	if resp.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.Code)
	}
}

func TestNonGETMethodsAreRejected(t *testing.T) {
	h := &Handler{Recorder: newTestRecorder(t)}

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, httptest.NewRequest(method, "/pkgproxy/v1/stats", nil))

		if resp.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s /pkgproxy/v1/stats: status = %d, want 405", method, resp.Code)
		}
	}
}

func TestUnknownPathIs404(t *testing.T) {
	h := &Handler{Recorder: newTestRecorder(t)}

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/pkgproxy/v1/stats/prune", nil))

	if resp.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.Code)
	}
}

// TestOldPathsAre404 checks that the routes are only under Prefix: the
// bare /v1/ paths are not pkgproxy's.
func TestOldPathsAre404(t *testing.T) {
	h := &Handler{Recorder: newTestRecorder(t)}

	for _, path := range []string{"/v1/stats", "/v1/info"} {
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, path, nil))

		if resp.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, resp.Code)
		}
	}
}

func TestServeInfo(t *testing.T) {
	h := &Handler{Recorder: newTestRecorder(t), Info: Info{Addr: ":8080", LXDTLSAddr: ":8443", SetupPage: true, Version: "v0.9.0"}}

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/pkgproxy/v1/info", nil))

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.Code)
	}

	if body := resp.Body.String(); !strings.Contains(body, `"version":"v0.9.0"`) {
		t.Errorf("body %s does not report the version", body)
	}

	var got Info
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}

	if got != h.Info {
		t.Fatalf("got %+v, want %+v", got, h.Info)
	}
}

// getInfo returns the body of GET /pkgproxy/v1/info from h.
func getInfo(t *testing.T, h *Handler) string {
	t.Helper()

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/pkgproxy/v1/info", nil))

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.Code)
	}

	return resp.Body.String()
}

// TestServeInfo_Offline checks that /pkgproxy/v1/info reports the offline switch
// as it is at each request: its mode, and each upstream a breaker is not
// closed for.
func TestServeInfo_Offline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sw := new(offline.Switch)
		h := &Handler{Recorder: newTestRecorder(t), Info: Info{Addr: ":3142", LXDTLSAddr: "off", SetupPage: true, Version: "v0.9.0"}, Offline: sw}

		const prefix = `{"addr":":3142","lxd_tls_addr":"off","setup_page":true,"version":"v0.9.0",`

		if got, want := getInfo(t, h), prefix+`"offline":{"mode":"never","upstreams":[]}}`+"\n"; got != want {
			t.Errorf("never:\n got %s\nwant %s", got, want)
		}

		sw.SetMode(offline.ModeOffline)

		if got, want := getInfo(t, h), prefix+`"offline":{"mode":"offline","upstreams":[]}}`+"\n"; got != want {
			t.Errorf("offline:\n got %s\nwant %s", got, want)
		}

		sw.SetMode(offline.ModeStoreOverloaded)
		sw.SetAutomatic(offline.AutomaticAirplaneMode)

		if got, want := getInfo(t, h), prefix+`"offline":{"mode":"offline","automatic":"airplane-mode","configured_mode":"store-overloaded","upstreams":[]}}`+"\n"; got != want {
			t.Errorf("automatic:\n got %s\nwant %s", got, want)
		}

		sw.SetAutomatic("")

		rt := sw.Transport(roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"90"}}, Body: http.NoBody}, nil
		}))

		resp, err := rt.RoundTrip(httptest.NewRequest(http.MethodGet, "http://store.example/", nil))
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		if got, want := getInfo(t, h), prefix+`"offline":{"mode":"store-overloaded","upstreams":[{"host":"store.example","state":"open","retry_in_seconds":90}]}}`+"\n"; got != want {
			t.Errorf("store-overloaded:\n got %s\nwant %s", got, want)
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestServeStats_SaysWhichEntriesAreContent: every entry carries
// "content", true for a download saved and false for metadata, both in
// the one ranking.
func TestServeStats_SaysWhichEntriesAreContent(t *testing.T) {
	r := newTestRecorder(t)
	r.RecordAptServe("deb.debian.org/debian/pool/main/h/hello/hello.deb", 10, 10, true)
	r.RecordAptServe("deb.debian.org/debian/dists/bookworm/InRelease", 20, 20, true)

	h := &Handler{Recorder: r}

	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/pkgproxy/v1/stats", nil))

	const want = `[{"type":"apt","key":"deb.debian.org/debian/dists/bookworm/InRelease","content":false,"size-bytes":20,"hits":1,"fetches":0,"bytes-saved":20},` +
		`{"type":"apt","key":"deb.debian.org/debian/pool/main/h/hello/hello.deb","content":true,"size-bytes":10,"hits":1,"fetches":0,"bytes-saved":10}]`

	if got := strings.TrimSpace(resp.Body.String()); got != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}
}
