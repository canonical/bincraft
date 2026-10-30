// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package snapd is a nested Go module so that its tests can use snapd's own
// store client and assertion code, as a snapd would, as the other end of
// pkgproxy's snap side, without the main module depending on snapd. They
// check what pkgproxy's own tests cannot: that snapd accepts what pkgproxy
// answers, in particular the refresh results it synthesises while offline.
package snapd

import (
	"context"
	"crypto/sha3"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/snapcore/snapd/asserts"
	"github.com/snapcore/snapd/asserts/assertstest"
	"github.com/snapcore/snapd/asserts/snapasserts"
	"github.com/snapcore/snapd/overlord/auth"
	"github.com/snapcore/snapd/progress"
	"github.com/snapcore/snapd/snap"
	"github.com/snapcore/snapd/store"

	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/snapproxy"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// The snap the fake store knows.
const (
	snapName   = "hello"
	snapID     = "helloidhelloidhelloidhelloid1234"
	snapRev    = 7
	devAccount = "devaccount"
)

var snapBlob = []byte("not really a squashfs, but snapd only hashes it")

// fakeStore is a store with one snap, whose assertions are signed by a
// real (test) assertion stack, so that snapd's own verification runs.
type fakeStore struct {
	t          *testing.T
	srv        *httptest.Server
	requests   atomic.Int64
	deviceAuth atomic.Int64 // requests that carried a device session
	stack      *assertstest.StoreStack
	assertions map[string]asserts.Assertion // by path under /v2/assertions/
	digestHex  string
	digestB64  string
}

func newFakeStore(t *testing.T) *fakeStore {
	t.Helper()

	sum := sha3.Sum384(snapBlob)
	fs := &fakeStore{
		t:          t,
		stack:      assertstest.NewStoreStack("canonical", nil),
		assertions: map[string]asserts.Assertion{},
		digestHex:  hex.EncodeToString(sum[:]),
		digestB64:  base64.RawURLEncoding.EncodeToString(sum[:]),
	}

	now := time.Now().UTC().Format(time.RFC3339)

	dev := assertstest.NewAccount(fs.stack, devAccount, map[string]any{"account-id": devAccount, "validation": "unproven", "timestamp": now}, "")

	decl, err := fs.stack.Sign(asserts.SnapDeclarationType, map[string]any{
		"series": "16", "snap-id": snapID, "publisher-id": devAccount, "snap-name": snapName, "timestamp": now,
	}, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	rev, err := fs.stack.Sign(asserts.SnapRevisionType, map[string]any{
		"snap-sha3-384": fs.digestB64, "snap-id": snapID, "snap-size": fmt.Sprint(len(snapBlob)),
		"snap-revision": fmt.Sprint(snapRev), "developer-id": devAccount, "timestamp": now,
	}, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	// The root account key and the canonical account are built into snapd
	// (here, trusted by its database), so snapd never fetches them. A cache
	// has to be told about them, or it would think the chain incomplete: see
	// warmBuiltIns.
	for _, a := range []asserts.Assertion{dev, decl, rev, fs.stack.StoreAccountKey(""), fs.stack.TrustedAccount, fs.stack.TrustedKey} {
		fs.assertions[path(a.Ref())] = a
	}

	fs.srv = httptest.NewServer(http.HandlerFunc(fs.serve))
	t.Cleanup(fs.srv.Close)

	return fs
}

func path(ref *asserts.Ref) string {
	return ref.Type.Name + "/" + strings.Join(asserts.ReducePrimaryKey(ref.Type, ref.PrimaryKey), "/")
}

func (fs *fakeStore) serve(w http.ResponseWriter, r *http.Request) {
	fs.requests.Add(1)

	if r.Header.Get("Snap-Device-Authorization") != "" {
		fs.deviceAuth.Add(1)
	}

	switch {
	case r.URL.Path == "/v2/snaps/refresh" && r.Method == http.MethodPost:
		fs.refresh(w, r)
	case strings.HasPrefix(r.URL.Path, "/v2/assertions/"):
		a, ok := fs.assertions[strings.TrimPrefix(r.URL.Path, "/v2/assertions/")]
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error-list":[{"code":"not-found","message":"not found"}]}`))

			return
		}

		w.Header().Set("Content-Type", "application/x.ubuntu.assertion; bundle=y")
		_, _ = w.Write(asserts.Encode(a))
	case r.URL.Path == "/v2/snaps/find":
		fs.find(w, r)
	case r.URL.Path == "/cdn/"+snapName+".snap":
		_, _ = w.Write(snapBlob)
	default:
		http.NotFound(w, r)
	}
}

// find answers a search as the store does: with the matches in the shape
// observed of the real one (revision{} and snap{} apart, no download URL),
// Cache-Control for five minutes, and the same for any spelling of the term.
// The one snap it has is featured too, which is what `snap find` with no term
// lists.
func (fs *fakeStore) find(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")

	q := r.URL.Query()
	featured := !q.Has("q") && q.Get("category") == "featured"

	if !featured && strings.ToLower(strings.TrimSpace(q.Get("q"))) != snapName {
		_, _ = w.Write([]byte(`{"results":[]}`))

		return
	}

	_, _ = fmt.Fprintf(w, `{"results":[{"name":%q,"snap-id":%q,`+
		`"revision":{"revision":%d,"version":"2.10","type":"app","base":"core20","confinement":"strict","channel":"stable","common-ids":[],"download":{"size":%d}},`+
		`"snap":{"title":"Hello","summary":"GNU Hello","description":"d","license":"MIT","private":false,"website":null,"contact":"","store-url":"","links":{},"media":[],"prices":{},"categories":[],`+
		`"publisher":{"id":%q,"username":%q,"display-name":"Dev","validation":"unproven"}}}]}`,
		snapName, snapID, snapRev, len(snapBlob), devAccount, devAccount)
}

func (fs *fakeStore) refresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actions []struct {
			Action      string `json:"action"`
			InstanceKey string `json:"instance-key"`
			Name        string `json:"name"`
			SnapID      string `json:"snap-id"`
		} `json:"actions"`
		Context []struct {
			SnapID      string `json:"snap-id"`
			InstanceKey string `json:"instance-key"`
		} `json:"context"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	var results []string

	for _, a := range req.Actions {
		name := a.Name

		for _, c := range req.Context {
			if c.InstanceKey == a.InstanceKey && c.SnapID == snapID {
				name = snapName
			}
		}

		if name != snapName {
			results = append(results, fmt.Sprintf(`{"result":"error","instance-key":%q,"name":%q,"error":{"code":"name-not-found","message":"No snap named %q found in series 16."}}`, a.InstanceKey, name, name))

			continue
		}

		results = append(results, fmt.Sprintf(`{"result":%q,"instance-key":%q,"name":%q,"snap-id":%q,"effective-channel":"latest/stable","released-at":"2022-01-14T02:01:54Z","snap":%s}`,
			a.Action, a.InstanceKey, snapName, snapID, fs.snapObject()))
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Snap-Store-Version", "107")
	_, _ = fmt.Fprintf(w, `{"results":[%s],"error-list":[]}`, strings.Join(results, ","))
}

func (fs *fakeStore) snapObject() string {
	return fmt.Sprintf(`{"name":%q,"snap-id":%q,"revision":%d,"version":"2.10","type":"app","base":"core20","confinement":"strict",`+
		`"epoch":{"read":[0],"write":[0]},"architectures":["all"],"summary":"s","title":"Hello","description":"d","license":"MIT",`+
		`"created-at":"2022-01-14T02:01:54Z","private":false,"website":"","contact":"","store-url":"","links":{},"media":[],"prices":{},"common-ids":[],`+
		`"publisher":{"id":%q,"username":%q,"display-name":"Dev","validation":"unproven"},`+
		`"download":{"url":%q,"sha3-384":%q,"size":%d,"deltas":[]}}`,
		snapName, snapID, snapRev, devAccount, devAccount, fs.srv.URL+"/cdn/"+snapName+".snap", fs.digestHex, len(snapBlob))
}

// proxy is pkgproxy's snap side in front of the fake store, switchable.
type proxy struct {
	srv *httptest.Server
	sw  *offline.Switch
}

func newProxy(t *testing.T, fs *fakeStore) *proxy {
	t.Helper()

	storeURL, err := url.Parse(fs.srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	sw := new(offline.Switch)
	handler := &snapproxy.Handler{Store: memstore.New(), StoreURL: storeURL, Transport: sw.Transport(nil), Offline: sw}
	srv := httptest.NewServer(offline.MiddlewareAnswer(sw, handler, snapproxy.RefusedAnswer))
	t.Cleanup(srv.Close)

	return &proxy{srv: srv, sw: sw}
}

// client is snapd's store client, as snapd configures it, pointed at base.
func client(t *testing.T, base string) *store.Store {
	t.Helper()

	return clientWith(t, base, nil)
}

// clientWith is client for a device whose state is dauth: snapd sends the
// session macaroon of a device that has registered a serial on every request
// but the catalogue's.
func clientWith(t *testing.T, base string, dauth store.DeviceAndAuthContext) *store.Store {
	t.Helper()

	u, err := url.Parse(base + "/")
	if err != nil {
		t.Fatal(err)
	}

	return store.New(&store.Config{StoreBaseURL: u, Architecture: "amd64", Series: "16"}, dauth)
}

// deviceWithSession is the device state of a registered device, as snapd
// keeps it: with a serial and a session macaroon of the store.
type deviceWithSession struct{}

func (deviceWithSession) Device() (*auth.DeviceState, error) {
	return &auth.DeviceState{Brand: "brand", Model: "model", Serial: "serial", SessionMacaroon: "session"}, nil
}

func (deviceWithSession) UpdateDeviceAuth(d *auth.DeviceState, _ string) (*auth.DeviceState, error) {
	return d, nil
}

func (deviceWithSession) UpdateUserAuth(u *auth.UserState, _ []string) (*auth.UserState, error) {
	return u, nil
}

func (deviceWithSession) StoreID(fallback string) (string, error) { return fallback, nil }

func (deviceWithSession) DeviceSessionRequestParams(string) (*store.DeviceSessionRequestParams, error) {
	return nil, errors.New("the session is already there")
}

func (deviceWithSession) ProxyStoreParams(u *url.URL) (string, *url.URL, error) { return "", u, nil }
func (deviceWithSession) CloudInfo() (*auth.CloudInfo, error)                   { return nil, nil }
func (deviceWithSession) StoreOffline() (bool, error)                           { return false, nil }
func (deviceWithSession) WithSnapStoreDelta() bool                              { return false }

// install does what snapd does to install a snap from the store: ask for
// it, download it, fetch the assertions that vouch for it into a database
// that trusts only the test root, and cross-check them with the blob.
func (fs *fakeStore) install(t *testing.T, sto *store.Store, name string) error {
	t.Helper()

	results, _, err := sto.SnapAction(context.Background(), nil, []*store.SnapAction{{Action: "install", InstanceName: name, Channel: "stable"}}, nil, nil, nil)
	if err != nil {
		return err
	}

	if len(results) != 1 {
		t.Fatalf("results = %v, want one", results)
	}

	info := results[0].Info

	target := filepath.Join(t.TempDir(), name+".snap")
	if err := sto.Download(context.Background(), name, target, &info.DownloadInfo, progress.Null, nil, nil); err != nil {
		return fmt.Errorf("cannot download: %w", err)
	}

	if got, err := os.ReadFile(target); err != nil || string(got) != string(snapBlob) {
		t.Fatalf("downloaded %q, %v, want the blob", got, err)
	}

	db, err := asserts.OpenDatabase(&asserts.DatabaseConfig{Backstore: asserts.NewMemoryBackstore(), Trusted: fs.stack.Trusted})
	if err != nil {
		t.Fatal(err)
	}

	f := asserts.NewFetcher(db,
		func(ref *asserts.Ref) (asserts.Assertion, error) { return sto.Assertion(ref.Type, ref.PrimaryKey, nil) },
		db.Add)

	if err := f.Fetch(&asserts.Ref{Type: asserts.SnapRevisionType, PrimaryKey: []string{fs.digestB64}}); err != nil {
		return fmt.Errorf("cannot fetch assertions: %w", err)
	}

	if _, err := snapasserts.CrossCheck(name, fs.digestB64, "", uint64(info.Size), &info.SideInfo, nil, db); err != nil {
		return fmt.Errorf("cannot cross-check: %w", err)
	}

	return nil
}

// warmBuiltIns asks the proxy for the assertions snapd has built in, which
// it never asks for: the real ones are known to pkgproxy by their ids, the
// test stack's root is not.
func (fs *fakeStore) warmBuiltIns(t *testing.T, proxyURL string) {
	t.Helper()

	for _, a := range []asserts.Assertion{fs.stack.TrustedAccount, fs.stack.TrustedKey} {
		resp, err := http.Get(proxyURL + "/v2/assertions/" + path(a.Ref()) + "?max-format=0")
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("warm %s: %d", path(a.Ref()), resp.StatusCode)
		}
	}
}

func TestSnapdInstallsThroughTheProxyOnline(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)

	if err := fs.install(t, client(t, p.srv.URL), snapName); err != nil {
		t.Fatalf("online install through the proxy: %v", err)
	}
}

func TestSnapdInstallsFromTheCacheOffline(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)

	if err := fs.install(t, client(t, p.srv.URL), snapName); err != nil {
		t.Fatalf("online install through the proxy: %v", err)
	}

	fs.warmBuiltIns(t, p.srv.URL)

	p.sw.SetMode(offline.ModeOffline)

	before := fs.requests.Load()

	// A fresh client, as another machine would be.
	if err := fs.install(t, client(t, p.srv.URL), snapName); err != nil {
		t.Fatalf("offline install: %v", err)
	}

	if got := fs.requests.Load() - before; got != 0 {
		t.Errorf("store requests while offline = %d, want 0", got)
	}
}

func TestSnapdIsToldAnUncachedSnapIsNotAvailableOffline(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)
	p.sw.SetMode(offline.ModeOffline)

	err := fs.install(t, client(t, p.srv.URL), snapName)

	var actionErr *store.SnapActionError
	if !errors.As(err, &actionErr) || actionErr.Install[snapName] == nil || !strings.Contains(actionErr.Install[snapName].Error(), "pkgproxy is not contacting the store") {
		t.Errorf("err = %v, want snapd to report the install error with pkgproxy's message", err)
	}
}

func TestSnapdReadsTheOfflineAnswerToARefreshAsNoUpdate(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)

	current := []*store.CurrentSnap{{
		InstanceName: snapName, SnapID: snapID, Revision: snap.R(snapRev - 1), TrackingChannel: "stable", Epoch: snap.E("0"),
	}}
	refresh := []*store.SnapAction{{Action: "refresh", InstanceName: snapName}}

	// Online, the store offers revision 7 to a client at 6, and the proxy
	// records it; the blob and the assertions get cached by installing.
	results, _, err := client(t, p.srv.URL).SnapAction(context.Background(), current, refresh, nil, nil, nil)
	if err != nil || len(results) != 1 || results[0].Revision != snap.R(snapRev) {
		t.Fatalf("online refresh: %v, %v", results, err)
	}

	if err := fs.install(t, client(t, p.srv.URL), snapName); err != nil {
		t.Fatal(err)
	}

	fs.warmBuiltIns(t, p.srv.URL)
	p.sw.SetMode(offline.ModeOffline)

	// A client at 6 is offered 7, from the record.
	results, _, err = client(t, p.srv.URL).SnapAction(context.Background(), current, refresh, nil, nil, nil)
	if err != nil || len(results) != 1 || results[0].Revision != snap.R(snapRev) || results[0].Channel != "latest/stable" {
		t.Errorf("offline refresh from 6: %v, %v, want revision 7 on latest/stable", results, err)
	}

	// A client at 7 is told there is no update: what snapd makes of a
	// result that names the revision it already has.
	current[0].Revision = snap.R(snapRev)

	_, _, err = client(t, p.srv.URL).SnapAction(context.Background(), current, refresh, nil, nil, nil)

	var actionErr *store.SnapActionError
	if !errors.As(err, &actionErr) || !errors.Is(actionErr.Refresh[snapName], store.ErrNoUpdateAvailable) {
		t.Errorf("offline refresh from 7: err = %v, want ErrNoUpdateAvailable", err)
	}
}

// TestSnapdRefreshesOfflineASnapOnlyInstalledThroughTheProxy has no online
// refresh to record: the proxy answers from what the install was answered
// with.
func TestSnapdRefreshesOfflineASnapOnlyInstalledThroughTheProxy(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)

	if err := fs.install(t, client(t, p.srv.URL), snapName); err != nil {
		t.Fatal(err)
	}

	fs.warmBuiltIns(t, p.srv.URL)
	p.sw.SetMode(offline.ModeOffline)

	current := []*store.CurrentSnap{{
		InstanceName: snapName, SnapID: snapID, Revision: snap.R(snapRev - 1), TrackingChannel: "stable", Epoch: snap.E("0"),
	}}
	refresh := []*store.SnapAction{{Action: "refresh", InstanceName: snapName}}

	results, _, err := client(t, p.srv.URL).SnapAction(context.Background(), current, refresh, nil, nil, nil)
	if err != nil || len(results) != 1 || results[0].Revision != snap.R(snapRev) {
		t.Errorf("offline refresh from 6: %v, %v, want revision 7", results, err)
	}

	current[0].Revision = snap.R(snapRev)

	_, _, err = client(t, p.srv.URL).SnapAction(context.Background(), current, refresh, nil, nil, nil)

	var actionErr *store.SnapActionError
	if !errors.As(err, &actionErr) || !errors.Is(actionErr.Refresh[snapName], store.ErrNoUpdateAvailable) {
		t.Errorf("offline refresh from 7: err = %v, want ErrNoUpdateAvailable", err)
	}
}

// TestSnapdOnARegisteredDeviceInstallsFromTheCacheOffline is the case of
// every Ubuntu Core and brand device: snapd sends its device session on
// the refresh, assertion and download requests, and the proxy must cache
// and record for it as for any other client, or it could never be offline.
func TestSnapdOnARegisteredDeviceInstallsFromTheCacheOffline(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)

	if err := fs.install(t, clientWith(t, p.srv.URL, deviceWithSession{}), snapName); err != nil {
		t.Fatalf("online install through the proxy: %v", err)
	}

	if fs.deviceAuth.Load() == 0 {
		t.Fatal("the store saw no device session: the test does not test a registered device")
	}

	fs.warmBuiltIns(t, p.srv.URL)

	p.sw.SetMode(offline.ModeOffline)

	before := fs.requests.Load()

	// Another registered device, and an unregistered one.
	for name, sto := range map[string]*store.Store{
		"registered":   clientWith(t, p.srv.URL, deviceWithSession{}),
		"unregistered": client(t, p.srv.URL),
	} {
		if err := fs.install(t, sto, snapName); err != nil {
			t.Errorf("%s device, offline: %v", name, err)
		}
	}

	if got := fs.requests.Load() - before; got != 0 {
		t.Errorf("store requests while offline = %d, want 0", got)
	}
}

// TestSnapdFailsFastAndWithTheProxysMessageWhenAnAssertionIsNotCached is
// what a 503 would not do: snapd retries every 5xx for about half a minute,
// and shows nothing of its body. With the 424 and the error list, it
// reports at once, with pkgproxy's message.
func TestSnapdFailsFastAndWithTheProxysMessageWhenAnAssertionIsNotCached(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)
	p.sw.SetMode(offline.ModeOffline)

	start := time.Now()

	_, err := client(t, p.srv.URL).Assertion(asserts.AccountType, []string{devAccount}, nil)

	if err == nil || !strings.Contains(err.Error(), "pkgproxy is offline") {
		t.Errorf("err = %v, want snapd to report pkgproxy's message", err)
	}

	var notFound *asserts.NotFoundError
	if errors.As(err, &notFound) {
		t.Errorf("err = %v, want it not mistaken for the assertion being absent", err)
	}

	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("snapd took %v to fail: it retried", took)
	}
}

// find is what snapd does for `snap find <term>`.
func find(t *testing.T, sto *store.Store, term string) ([]*snap.Info, error) {
	t.Helper()

	return sto.Find(context.Background(), &store.Search{Query: term}, nil)
}

func TestSnapdFindsFromTheCacheOffline(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)

	online, err := find(t, client(t, p.srv.URL), "hello")
	if err != nil || len(online) != 1 {
		t.Fatalf("online find: %v, %v", online, err)
	}

	p.sw.SetMode(offline.ModeOffline)

	before := fs.requests.Load()

	// Another client, searching for the same by another spelling.
	for _, term := range []string{"hello", " HELLO ", "Hello"} {
		got, err := find(t, client(t, p.srv.URL), term)
		if err != nil || len(got) != 1 {
			t.Fatalf("offline find %q: %v, %v", term, got, err)
		}

		if got[0].SnapName() != online[0].SnapName() || got[0].Version != online[0].Version || got[0].SnapID != online[0].SnapID ||
			got[0].Publisher.Username != online[0].Publisher.Username || got[0].Summary() != online[0].Summary() {
			t.Errorf("offline find %q: %+v, want what the store said online: %+v", term, got[0], online[0])
		}
	}

	if got := fs.requests.Load() - before; got != 0 {
		t.Errorf("store requests while offline = %d, want 0", got)
	}
}

// featured is what snapd does for `snap find` with no term.
func featured(t *testing.T, sto *store.Store) ([]*snap.Info, error) {
	t.Helper()

	return sto.Find(context.Background(), &store.Search{Category: "featured"}, nil)
}

func TestSnapdFindsTheFeaturedFromTheCacheOffline(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)

	online, err := featured(t, client(t, p.srv.URL))
	if err != nil || len(online) != 1 {
		t.Fatalf("online featured: %v, %v", online, err)
	}

	p.sw.SetMode(offline.ModeOffline)

	before := fs.requests.Load()

	if got, err := featured(t, client(t, p.srv.URL)); err != nil || len(got) != 1 || got[0].SnapName() != online[0].SnapName() {
		t.Errorf("offline featured: %v, %v, want what the store said online: %v", got, err, online)
	}

	if got := fs.requests.Load() - before; got != 0 {
		t.Errorf("store requests while offline = %d, want 0", got)
	}
}

func TestSnapdFindOfAnUnseenTermFailsFastWithTheProxysMessage(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)

	if _, err := find(t, client(t, p.srv.URL), "hello"); err != nil {
		t.Fatal(err)
	}

	p.sw.SetMode(offline.ModeOffline)

	start := time.Now()

	_, err := find(t, client(t, p.srv.URL), "never-searched")
	if err == nil || !strings.Contains(err.Error(), "pkgproxy is offline") {
		t.Errorf("err = %v, want snapd to report pkgproxy's message, not an empty result", err)
	}

	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("snapd took %v to fail: it retried", took)
	}
}

func TestSnapdOnARegisteredDeviceFindsFromTheCacheOffline(t *testing.T) {
	fs := newFakeStore(t)
	p := newProxy(t, fs)

	if _, err := find(t, clientWith(t, p.srv.URL, deviceWithSession{}), "hello"); err != nil {
		t.Fatal(err)
	}

	if fs.deviceAuth.Load() == 0 {
		t.Fatal("the store saw no device session: the test does not test a registered device")
	}

	p.sw.SetMode(offline.ModeOffline)

	if got, err := find(t, clientWith(t, p.srv.URL, deviceWithSession{}), "hello"); err != nil || len(got) != 1 {
		t.Errorf("offline find on a registered device: %v, %v", got, err)
	}
}
