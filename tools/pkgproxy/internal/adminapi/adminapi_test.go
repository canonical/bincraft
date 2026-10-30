// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package adminapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/lxdprovision"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
	"gitlab.com/zygoon/pkgproxy/internal/store"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// newTestHarness points lxdprovision.Dir() at a fresh temp directory (via
// $SNAP_COMMON) and returns an httptest.Server fronting a fresh Handler.
func newTestHarness(t *testing.T) *httptest.Server {
	t.Helper()
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	srv := httptest.NewServer(&Handler{})
	t.Cleanup(srv.Close)

	return srv
}

// newTestHarnessWithStore is newTestHarness plus an AptStore, for
// DELETE /pkgproxy/v1/cache tests.
func newTestHarnessWithStore(t *testing.T, st store.Store) *httptest.Server {
	t.Helper()
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	srv := httptest.NewServer(&Handler{AptStore: st})
	t.Cleanup(srv.Close)

	return srv
}

// TestServeLxdProvisionWrite_WritesFiles verifies POST /pkgproxy/v1/lxd-provision
// with a valid host/port body writes internal/lxdprovision's files and
// returns 200.
func TestServeLxdProvisionWrite_WritesFiles(t *testing.T) {
	srv := newTestHarness(t)

	resp, err := http.Post(srv.URL+"/pkgproxy/v1/lxd-provision", "application/json", strings.NewReader(`{"host":"10.0.2.2","port":":3142"}`))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	aptConf, err := os.ReadFile(lxdprovision.AptConfPath())
	if err != nil {
		t.Fatalf("reading %s: %v", lxdprovision.AptConfPath(), err)
	}

	if want := `Acquire::http::Proxy "http://10.0.2.2:3142";` + "\n" + lxdprovision.AptNoRetryDelayConf + "\n"; string(aptConf) != want {
		t.Errorf("apt conf = %q, want %q", aptConf, want)
	}
}

// TestServeLxdProvisionWrite_MissingHostIsBadRequest verifies an empty
// "host" is rejected with 400, not silently accepted (which would write
// an unreachable "http://:port" proxy URL into the container's config —
// the exact class of bug TestSnapcraftLXDProject_EmptyBridgeIPFallsBackToHostname
// guards on the pkgproxyctl side; this guards the same thing server-side).
func TestServeLxdProvisionWrite_MissingHostIsBadRequest(t *testing.T) {
	srv := newTestHarness(t)

	resp, err := http.Post(srv.URL+"/pkgproxy/v1/lxd-provision", "application/json", strings.NewReader(`{"port":":3142"}`))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}

	if _, err := os.Stat(lxdprovision.Dir()); !os.IsNotExist(err) {
		t.Errorf("Dir() = %q should not have been created for a rejected request, stat err = %v", lxdprovision.Dir(), err)
	}
}

// TestServeLxdProvisionWrite_MalformedJSONIsBadRequest verifies a body
// that isn't valid JSON is rejected with 400.
func TestServeLxdProvisionWrite_MalformedJSONIsBadRequest(t *testing.T) {
	srv := newTestHarness(t)

	resp, err := http.Post(srv.URL+"/pkgproxy/v1/lxd-provision", "application/json", strings.NewReader(`not json`))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

// TestServeLxdProvisionRemove_RemovesFiles verifies DELETE
// /pkgproxy/v1/lxd-provision removes what a prior POST wrote.
func TestServeLxdProvisionRemove_RemovesFiles(t *testing.T) {
	srv := newTestHarness(t)

	resp, err := http.Post(srv.URL+"/pkgproxy/v1/lxd-provision", "application/json", strings.NewReader(`{"host":"10.0.2.2","port":":3142"}`))
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	req, err := http.NewRequest(http.MethodDelete, srv.URL+"/pkgproxy/v1/lxd-provision", nil)
	if err != nil {
		t.Fatal(err)
	}

	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	if _, err := os.Stat(lxdprovision.Dir()); !os.IsNotExist(err) {
		t.Errorf("Dir() = %q still exists after DELETE, stat err = %v", lxdprovision.Dir(), err)
	}
}

// TestServeMux_WrongMethodIsRejected verifies GET /pkgproxy/v1/lxd-provision
// (neither route registered) gets net/http's default 405, matching
// statsapi.Handler's "method-prefixed mux patterns" precedent.
func TestServeMux_WrongMethodIsRejected(t *testing.T) {
	srv := newTestHarness(t)

	resp, err := http.Get(srv.URL + "/pkgproxy/v1/lxd-provision")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
}

// TestOldPathsAre404 checks that the routes are only under Prefix: the
// bare /v1/ paths are not pkgproxy's.
func TestOldPathsAre404(t *testing.T) {
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	h := &Handler{AptStore: memstore.New(), Offline: new(offline.Switch)}

	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/v1/lxd-provision"},
		{http.MethodDelete, "/v1/lxd-provision"},
		{http.MethodDelete, "/v1/cache"},
		{http.MethodGet, "/v1/offline"},
		{http.MethodPut, "/v1/offline"},
	} {
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, httptest.NewRequest(route.method, route.path, strings.NewReader("{}")))

		if resp.Code != http.StatusNotFound {
			t.Errorf("%s %s: status = %d, want 404", route.method, route.path, resp.Code)
		}
	}
}

// TestPrefix_MatchesStatsAPI checks that both sockets serve pkgproxy's API
// under the same prefix.
func TestPrefix_MatchesStatsAPI(t *testing.T) {
	if Prefix != statsapi.Prefix {
		t.Errorf("adminapi.Prefix = %q, statsapi.Prefix = %q, want them equal", Prefix, statsapi.Prefix)
	}
}

// putObject commits a trivial object at key in st, for tests that need a
// cache entry to exist before deleting it.
func putObject(t *testing.T, st store.Store, key string) {
	t.Helper()

	w, err := st.Create(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := w.Write([]byte("content")); err != nil {
		t.Fatal(err)
	}

	if err := w.Commit(context.Background(), store.ObjectMeta{Size: 7}); err != nil {
		t.Fatal(err)
	}
}

func deleteCache(t *testing.T, srv *httptest.Server, body string) *http.Response {
	t.Helper()

	req, err := http.NewRequest(http.MethodDelete, srv.URL+"/pkgproxy/v1/cache", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	return resp
}

// TestServeCacheDelete_DeletesEntry verifies DELETE /pkgproxy/v1/cache resolves
// the given URL the same way the apt proxy would and removes the
// resulting entry from AptStore — the server-side half of pkgproxyctl's
// "cache invalidate" subcommand.
func TestServeCacheDelete_DeletesEntry(t *testing.T) {
	st := memstore.New()
	key := "deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages.gz"
	putObject(t, st, key)

	srv := newTestHarnessWithStore(t, st)

	resp := deleteCache(t, srv, `{"url":"http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages.gz"}`)
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	if _, err := st.Stat(context.Background(), key); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Stat after delete: err = %v, want ErrNotFound", err)
	}
}

// TestServeCacheDelete_UnknownKeyStillSucceeds verifies deleting a URL
// with nothing cached for it is a no-op success, matching Store.Delete's
// own idempotency — so invalidating twice, or an entry that was never
// fetched, both just work.
func TestServeCacheDelete_UnknownKeyStillSucceeds(t *testing.T) {
	srv := newTestHarnessWithStore(t, memstore.New())

	resp := deleteCache(t, srv, `{"url":"http://deb.debian.org/debian/dists/bookworm/InRelease"}`)
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

// TestServeCacheDelete_PassthroughURLIsBadRequest verifies a URL with no
// dists/ or pool/ segment (nothing the apt proxy would ever cache) is
// rejected rather than silently accepted.
func TestServeCacheDelete_PassthroughURLIsBadRequest(t *testing.T) {
	srv := newTestHarnessWithStore(t, memstore.New())

	resp := deleteCache(t, srv, `{"url":"http://deb.debian.org/robots.txt"}`)
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

// TestServeCacheDelete_MissingURLIsBadRequest verifies an empty "url" is
// rejected with 400.
func TestServeCacheDelete_MissingURLIsBadRequest(t *testing.T) {
	srv := newTestHarnessWithStore(t, memstore.New())

	resp := deleteCache(t, srv, `{}`)
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

// TestServeCacheDelete_MalformedJSONIsBadRequest verifies a body that
// isn't valid JSON is rejected with 400.
func TestServeCacheDelete_MalformedJSONIsBadRequest(t *testing.T) {
	srv := newTestHarnessWithStore(t, memstore.New())

	resp := deleteCache(t, srv, `not json`)
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

// TestServeCacheDelete_UnconfiguredStoreIsServiceUnavailable verifies a
// Handler with no AptStore (the zero value newTestHarness uses) rejects
// DELETE /pkgproxy/v1/cache with 503 rather than panicking on a nil Store.
func TestServeCacheDelete_UnconfiguredStoreIsServiceUnavailable(t *testing.T) {
	srv := newTestHarness(t)

	resp := deleteCache(t, srv, `{"url":"http://deb.debian.org/debian/pool/main/a/apt/apt.deb"}`)
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
}

func TestOffline_GetAndPut(t *testing.T) {
	sw := new(offline.Switch)
	srv := httptest.NewServer(&Handler{Offline: sw})
	t.Cleanup(srv.Close)

	state := func(method, body string) (int, string) {
		req, err := http.NewRequest(method, srv.URL+"/pkgproxy/v1/offline", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}

		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = resp.Body.Close() }()

		b, _ := io.ReadAll(resp.Body)

		return resp.StatusCode, strings.TrimSpace(string(b))
	}

	for _, tc := range []struct {
		name, method, body string
		wantCode           int
		wantBody           string
		wantMode           offline.Mode
	}{
		{"get", http.MethodGet, "", 200, `{"mode":"never","auto_offline":"off","restart_mode":"never"}`, offline.ModeNever},
		{"mode offline", http.MethodPut, `{"mode":"offline"}`, 200, `{"mode":"offline","auto_offline":"off","restart_mode":"never"}`, offline.ModeOffline},
		{"mode store-overloaded", http.MethodPut, `{"mode":"store-overloaded"}`, 200, `{"mode":"store-overloaded","auto_offline":"off","restart_mode":"never"}`, offline.ModeStoreOverloaded},
		{"old bool", http.MethodPut, `{"offline":true}`, 400, "", offline.ModeStoreOverloaded},
		{"unknown mode", http.MethodPut, `{"mode":"airplane"}`, 400, "", offline.ModeStoreOverloaded},
		{"neither", http.MethodPut, `{}`, 400, "", offline.ModeStoreOverloaded},
		{"garbage", http.MethodPut, `not json`, 400, "", offline.ModeStoreOverloaded},
	} {
		code, body := state(tc.method, tc.body)
		if code != tc.wantCode || (tc.wantBody != "" && body != tc.wantBody) || sw.Mode() != tc.wantMode {
			t.Errorf("%s: %d %s (mode %v), want %d %s (mode %v)", tc.name, code, body, sw.Mode(), tc.wantCode, tc.wantBody, tc.wantMode)
		}
	}

	if code, _ := state(http.MethodPut, `{"mode":"offline","extra":1}`); code != http.StatusBadRequest || sw.On() {
		t.Errorf("PUT with an unknown field = %d (switch on %v), want 400 and unchanged", code, sw.On())
	}

	big := `{"mode":"offline","pad":"` + strings.Repeat("x", 2*maxOfflineBody) + `"}`
	if code, _ := state(http.MethodPut, big); code != http.StatusBadRequest || sw.On() {
		t.Errorf("PUT of an oversized body = %d (switch on %v), want 400 and unchanged", code, sw.On())
	}
}

// TestOffline_Persist checks that a mode set by PUT is handed to
// PersistOffline and becomes the restart mode, and that one that cannot be
// kept still applies, with the reason in the answer.
func TestOffline_Persist(t *testing.T) {
	sw := new(offline.Switch)

	var kept []offline.Mode

	fail := false
	h := &Handler{Offline: sw, OfflineStartMode: offline.ModeNever, PersistOffline: func(_ context.Context, m offline.Mode) error {
		if fail {
			return errors.New("snapd is away")
		}

		kept = append(kept, m)

		return nil
	}}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	put := func(body string) string {
		req, err := http.NewRequest(http.MethodPut, srv.URL+"/pkgproxy/v1/offline", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}

		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = resp.Body.Close() }()

		b, _ := io.ReadAll(resp.Body)

		return strings.TrimSpace(string(b))
	}

	if got, want := put(`{"mode":"store-overloaded"}`), `{"mode":"store-overloaded","auto_offline":"off","restart_mode":"store-overloaded","persistent":true}`; got != want {
		t.Errorf("PUT = %s, want %s", got, want)
	}

	fail = true

	if got, want := put(`{"mode":"offline"}`), `{"mode":"offline","auto_offline":"off","restart_mode":"store-overloaded","persistent":true,"persist_error":"snapd is away"}`; got != want {
		t.Errorf("PUT, failing to persist = %s, want %s", got, want)
	}

	if !sw.On() {
		t.Error("a mode that could not be kept did not apply")
	}

	if want := []offline.Mode{offline.ModeStoreOverloaded}; len(kept) != 1 || kept[0] != want[0] {
		t.Errorf("kept %v, want %v", kept, want)
	}
}

// TestOffline_Automatic pins how an automatic override (-auto-offline)
// shows, that a PUT ends it unless keep_automatic is set, and that it is
// never what gets persisted.
func TestOffline_Automatic(t *testing.T) {
	sw := new(offline.Switch)
	sw.SetMode(offline.ModeStoreOverloaded)

	var kept []offline.Mode

	h := &Handler{Offline: sw, OfflineStartMode: offline.ModeStoreOverloaded, AutoOffline: "network", PersistOffline: func(_ context.Context, m offline.Mode) error {
		kept = append(kept, m)

		return nil
	}}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	do := func(method, body string) string {
		t.Helper()

		req, err := http.NewRequest(method, srv.URL+"/pkgproxy/v1/offline", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}

		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = resp.Body.Close() }()

		b, _ := io.ReadAll(resp.Body)

		return strings.TrimSpace(string(b))
	}

	if got, want := do(http.MethodGet, ""), `{"mode":"store-overloaded","auto_offline":"network","restart_mode":"store-overloaded","persistent":true}`; got != want {
		t.Errorf("GET online = %s, want %s", got, want)
	}

	sw.SetAutomatic(offline.AutomaticAirplaneMode)

	if got, want := do(http.MethodGet, ""), `{"mode":"offline","configured_mode":"store-overloaded","automatic":"airplane-mode","auto_offline":"network","restart_mode":"store-overloaded","persistent":true}`; got != want {
		t.Errorf("GET automatically offline = %s, want %s", got, want)
	}

	// The configure hook re-applying the setting keeps the override.
	if got, want := do(http.MethodPut, `{"mode":"never","keep_automatic":true}`), `{"mode":"offline","configured_mode":"never","automatic":"airplane-mode","auto_offline":"network","restart_mode":"never","persistent":true}`; got != want {
		t.Errorf("PUT keep_automatic = %s, want %s", got, want)
	}

	// pkgproxyctl offline mode store-overloaded ends it.
	if got, want := do(http.MethodPut, `{"mode":"store-overloaded"}`), `{"mode":"store-overloaded","auto_offline":"network","restart_mode":"store-overloaded","persistent":true}`; got != want {
		t.Errorf("PUT = %s, want %s", got, want)
	}

	if sw.Automatic() != "" {
		t.Error("an explicit PUT left the automatic override in place")
	}

	if want := []offline.Mode{offline.ModeNever, offline.ModeStoreOverloaded}; !slices.Equal(kept, want) {
		t.Errorf("kept %v, want %v", kept, want)
	}
}

func TestOffline_NotConfiguredIs503(t *testing.T) {
	srv := newTestHarness(t)

	resp, err := srv.Client().Get(srv.URL + "/pkgproxy/v1/offline")
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("GET = %d, want 503", resp.StatusCode)
	}
}
