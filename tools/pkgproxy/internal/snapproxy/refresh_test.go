// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/snap"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

const refreshPath = "/v2/snaps/refresh"

// refreshFields is what snapd sends as "fields", abbreviated.
const refreshFields = `["download","epoch","revision","snap-id","type","version"]`

var refreshHeaders = map[string]string{
	"Snap-Device-Series":       "16",
	"Snap-Device-Architecture": "amd64",
	"Snap-Classic":             "true",
	"Content-Type":             "application/json",
}

// refreshStore is a fake store that knows snaps by name, answering install,
// refresh and download actions the way the real one is seen to: one result
// per action, echoing its instance-key.
type refreshStore struct {
	h     *testHarness
	snaps map[string]storedSnap // by name
	down  atomic.Bool
}

type storedSnap struct {
	id       string
	revision int
	blob     string
	epoch    string
	// withDelta makes the store offer a delta to the revision.
	withDelta bool
	// noAssertions leaves the assertions that vouch for the blob out of
	// the cache, as if no client had installed the snap through the proxy.
	noAssertions bool
	// private makes the store say the snap is private, and
	// privacyUnsaid leaves "private" out of its answers.
	private       bool
	privacyUnsaid bool
}

func newRefreshStore(t *testing.T, snaps map[string]storedSnap) (*testHarness, *refreshStore, *offline.Switch) {
	t.Helper()

	h := newTestHarness(t)
	rs := &refreshStore{h: h, snaps: snaps}

	h.handleCounting(refreshPath, rs.serve)

	for _, s := range snaps {
		blob := s.blob

		h.handleCounting("/cdn/"+s.id, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, blob) })
	}

	sw := new(offline.Switch)
	h.handler.Offline = sw
	h.handler.Transport = sw.Transport(h.handler.Transport)

	for _, s := range snaps {
		if !s.noAssertions {
			seedChain(t, h, s)
		}
	}

	return h, rs, sw
}

// seedChain puts into the cache what a client's install of s through the
// proxy would have: the assertions that vouch for its blob, under the
// keys they are cached by.
func seedChain(t *testing.T, h *testHarness, s storedSnap) {
	t.Helper()

	for path, text := range chainAssertions(t, s) {
		// snapd asks for each with the max-format it supports.
		q := url.Values{"max-format": {strconv.Itoa(snap.MaxSupportedFormats[strings.SplitN(path, "/", 2)[0]])}}

		if err := store.Put(t.Context(), h.handler.Store, assertionKey(snap.PathAssertionsPrefix+path, q), []byte(text), store.ObjectMeta{StoredAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
}

// chainAssertions are the assertions that vouch for the blob of s, by
// their path under /v2/assertions/.
func chainAssertions(t *testing.T, s storedSnap) map[string]string {
	t.Helper()

	key, err := snap.SnapRevisionKey(sha384Hex([]byte(s.blob)))
	if err != nil {
		t.Fatal(err)
	}

	return map[string]string{
		"snap-revision/" + key:        fmt.Sprintf("type: snap-revision\nsnap-sha3-384: %s\nsnap-id: %s\nsnap-revision: %d\ndeveloper-id: dev\nsign-key-sha3-384: storekey\n\nAAAA", key, s.id, s.revision),
		"snap-declaration/16/" + s.id: fmt.Sprintf("type: snap-declaration\nseries: 16\nsnap-id: %s\npublisher-id: dev\nsign-key-sha3-384: storekey\n\nBBBB", s.id),
		"account/dev":                 "type: account\naccount-id: dev\nsign-key-sha3-384: storekey\n\nCCCC",
		"account-key/storekey":        "type: account-key\naccount-id: canonical\npublic-key-sha3-384: storekey\nsign-key-sha3-384: -CvQKAwRQ5h3Ffn10FILJoEZUXOv6km9FwA80-Rcj-f-6jadQ89VRswHNiEB9Lxk\n\nDDDD",
	}
}

func (rs *refreshStore) result(instanceKey, action, name string, s storedSnap) string {
	deltas := "[]"
	if s.withDelta {
		deltas = fmt.Sprintf(`[{"format":"xdelta3","source":1,"target":%d,"url":%q,"sha3-384":%q,"size":3}]`, s.revision, rs.h.storeSrv.URL+"/cdn/delta", sha384Hex([]byte("dlt")))
	}

	private := fmt.Sprintf(`"private":%t,`, s.private)
	if s.privacyUnsaid {
		private = ""
	}

	return fmt.Sprintf(`{"result":%q,"instance-key":%q,"name":%q,"snap-id":%q,"effective-channel":"latest/stable","released-at":"2022-01-14T02:01:54Z",`+
		`"snap":{"name":%q,"snap-id":%q,"revision":%d,"version":"1","type":"app","epoch":%s,%s`+
		`"download":{"url":%q,"sha3-384":%q,"size":%d,"deltas":%s}}}`,
		action, instanceKey, name, s.id, name, s.id, s.revision, s.epoch, private,
		rs.h.storeSrv.URL+"/cdn/"+s.id, sha384Hex([]byte(s.blob)), len(s.blob), deltas)
}

func (rs *refreshStore) serve(w http.ResponseWriter, r *http.Request) {
	if rs.down.Load() {
		http.Error(w, "overloaded", http.StatusInternalServerError)

		return
	}

	var req refreshRequest
	_ = json.NewDecoder(r.Body).Decode(&req)

	var results []string

	for _, a := range req.Actions {
		name, known := a.Name, false

		var s storedSnap

		if a.Action == actionRefresh {
			for n, candidate := range rs.snaps {
				if candidate.id == a.SnapID || candidate.id == req.contextFor(a).SnapID {
					name, s, known = n, candidate, true
				}
			}
		} else {
			s, known = rs.snaps[name]
		}

		if !known {
			results = append(results, fmt.Sprintf(`{"result":"error","instance-key":%q,"name":%q,"error":{"code":"name-not-found","message":"nope"}}`, a.InstanceKey, name))

			continue
		}

		results = append(results, rs.result(a.InstanceKey, a.Action, name, s))
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Snap-Store-Version", "107")
	_, _ = fmt.Fprintf(w, `{"results":[%s],"error-list":[]}`, strings.Join(results, ","))
}

func install(instanceKey, name, channel string) string {
	return fmt.Sprintf(`{"action":"install","instance-key":%q,"name":%q,"channel":%q,"epoch":null}`, instanceKey, name, channel)
}

func (h *testHarness) refresh(t *testing.T, actions string, context string, headers map[string]string) (*http.Response, []map[string]any) {
	t.Helper()

	body := fmt.Sprintf(`{"context":[%s],"actions":[%s],"fields":%s}`, context, actions, refreshFields)

	merged := map[string]string{}
	for k, v := range refreshHeaders {
		merged[k] = v
	}

	for k, v := range headers {
		merged[k] = v
	}

	resp := h.do(t, http.MethodPost, refreshPath, []byte(body), merged)
	raw := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	var decoded struct {
		Results []map[string]any `json:"results"`
	}

	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("response is not JSON: %v: %s", err, raw)
		}
	}

	return resp, decoded.Results
}

func (h *testHarness) fetchBlob(t *testing.T, result map[string]any) string {
	t.Helper()

	url := result["snap"].(map[string]any)["download"].(map[string]any)["url"].(string)
	resp, body := h.get(t, strings.TrimPrefix(url, h.snapSrv.URL), nil)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("blob %s: %d", url, resp.StatusCode)
	}

	return body
}

var hello = storedSnap{id: "helloid", revision: 42, blob: "hello blob", epoch: `{"read":[0],"write":[0]}`}

func TestRefresh_InstallIsAnsweredFromTheRecordWhenOffline(t *testing.T) {
	h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

	resp, results := h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	if resp.StatusCode != http.StatusOK || len(results) != 1 {
		t.Fatalf("online: %d %v", resp.StatusCode, results)
	}

	if got := h.fetchBlob(t, results[0]); got != hello.blob {
		t.Fatalf("blob = %q", got)
	}

	online := h.hitCount(refreshPath)

	sw.SetMode(offline.ModeOffline)

	// Another client, another instance key.
	resp, results = h.refresh(t, install("install-7", "hello", "stable"), "", nil)
	if resp.StatusCode != http.StatusOK || len(results) != 1 {
		t.Fatalf("offline: %d %v", resp.StatusCode, results)
	}

	r := results[0]
	if r["result"] != "install" || r["instance-key"] != "install-7" || r["name"] != "hello" || r["effective-channel"] != "latest/stable" {
		t.Errorf("result = %v, want the recorded install of hello for instance-key install-7", r)
	}

	if got := r["snap"].(map[string]any)["revision"]; got != float64(42) {
		t.Errorf("revision = %v, want 42", got)
	}

	if got := h.fetchBlob(t, r); got != hello.blob {
		t.Errorf("offline blob = %q, want the cached one", got)
	}

	if resp.Header.Get("Snap-Store-Version") != "107" || resp.Header.Get("X-Pkgproxy-Synthesised") != "offline" {
		t.Errorf("headers = %v, want the store's version and the marker", resp.Header)
	}

	if got := h.hitCount(refreshPath); got != online {
		t.Errorf("store hits = %d, want %d: nothing offline", got, online)
	}
}

func TestRefresh_EachActionIsAnsweredOnItsOwn(t *testing.T) {
	h, _, sw := newRefreshStore(t, map[string]storedSnap{
		"hello":    hello,
		"uncached": {id: "uncachedid", revision: 1, blob: "never fetched", epoch: `{"read":[0],"write":[0]}`},
	})

	_, results := h.refresh(t, install("install-0", "hello", "stable")+","+install("install-1", "uncached", "stable"), "", nil)
	_ = h.fetchBlob(t, results[0])

	sw.SetMode(offline.ModeOffline)

	_, results = h.refresh(t, install("install-0", "hello", "stable")+","+install("install-1", "uncached", "stable")+","+install("install-2", "unknown", "stable")+","+install("install-3", "hello", "edge"), "", nil)
	if len(results) != 4 {
		t.Fatalf("results = %v, want one per action", results)
	}

	if results[0]["result"] != "install" {
		t.Errorf("hello: %v, want it installed", results[0])
	}

	for i, want := range map[int]string{1: "blob is not cached", 2: "no recorded answer", 3: "no recorded answer"} {
		e, _ := results[i]["error"].(map[string]any)
		if results[i]["result"] != "error" || e == nil || e["code"] != "pkgproxy-offline" || !strings.Contains(e["message"].(string), want) || results[i]["instance-key"] != fmt.Sprintf("install-%d", i) {
			t.Errorf("action %d: %v, want an error result with %q", i, results[i], want)
		}
	}
}

func TestRefresh_RefreshOnlyMovesForwardForTheSameEpoch(t *testing.T) {
	h, rs, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

	refreshAction := func(ctxRevision int, epoch string) (string, string) {
		return `{"action":"refresh","instance-key":"helloid","snap-id":"helloid"}`,
			fmt.Sprintf(`{"snap-id":"helloid","instance-key":"helloid","revision":%d,"tracking-channel":"stable","epoch":%s}`, ctxRevision, epoch)
	}

	// Record revision 42 as the answer to a refresh from revision 41.
	a, c := refreshAction(41, hello.epoch)
	_, results := h.refresh(t, a, c, nil)
	_ = h.fetchBlob(t, results[0])

	sw.SetMode(offline.ModeOffline)

	for _, tc := range []struct {
		name     string
		revision int
		epoch    string
		want     string // "" means a result, else a part of the error
	}{
		{"newer revision recorded", 41, hello.epoch, ""},
		{"already at the recorded revision", 42, hello.epoch, ""},
		{"ahead of the record", 43, hello.epoch, "than revision 43"},
		{"another epoch", 41, `{"read":[1],"write":[1]}`, "another epoch"},
		{"no epoch is epoch 0", 41, `null`, ""},
	} {
		a, c := refreshAction(tc.revision, tc.epoch)

		_, results := h.refresh(t, a, c, nil)
		if len(results) != 1 {
			t.Fatalf("%s: %v", tc.name, results)
		}

		switch e, _ := results[0]["error"].(map[string]any); {
		case tc.want == "" && results[0]["result"] != "refresh":
			t.Errorf("%s: %v, want a refresh result", tc.name, results[0])
		case tc.want != "" && (e == nil || !strings.Contains(e["message"].(string), tc.want)):
			t.Errorf("%s: %v, want an error with %q", tc.name, results[0], tc.want)
		}
	}

	_ = rs
}

func TestRefresh_FetchAssertionsActionsAreToldThereIsNothing(t *testing.T) {
	h, _, sw := newRefreshStore(t, nil)
	sw.SetMode(offline.ModeOffline)

	_, results := h.refresh(t, `{"action":"fetch-assertions","key":"g1","assertions":[]}`, "", nil)
	if len(results) != 1 || results[0]["result"] != "fetch-assertions" || results[0]["key"] != "g1" {
		t.Errorf("results = %v", results)
	}

	if urls, _ := results[0]["assertion-stream-urls"].([]any); urls == nil || len(urls) != 0 {
		t.Errorf("assertion-stream-urls = %v, want an empty list", results[0]["assertion-stream-urls"])
	}
}

func TestRefresh_AnswersAreScopedToSeriesArchitectureStoreAndFields(t *testing.T) {
	h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

	_, results := h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	_ = h.fetchBlob(t, results[0])

	sw.SetMode(offline.ModeOffline)

	for _, headers := range []map[string]string{
		{"Snap-Device-Architecture": "arm64"},
		{"Snap-Device-Store": "some-brand-store"},
		{"Snap-Classic": "false"},
	} {
		_, results := h.refresh(t, install("install-0", "hello", "stable"), "", headers)
		if len(results) != 1 || results[0]["result"] != "error" {
			t.Errorf("with %v: %v, want no recorded answer for another scope", headers, results)
		}
	}
}

func TestRefresh_ADeviceSessionOnThePublicStoreIsRecorded(t *testing.T) {
	h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

	_, results := h.refresh(t, install("install-0", "hello", "stable"), "", map[string]string{"Snap-Device-Authorization": "Macaroon root=x"})
	_ = h.fetchBlob(t, results[0])

	sw.SetMode(offline.ModeOffline)

	// Another client, with or without a session, is offered the same.
	for _, headers := range []map[string]string{nil, {"Snap-Device-Authorization": "Macaroon root=y"}} {
		_, results = h.refresh(t, install("install-0", "hello", "stable"), "", headers)
		if len(results) != 1 || results[0]["result"] != "install" {
			t.Errorf("with %v: %v, want the install recorded from a device with a session", headers, results)
		}
	}
}

func TestRefresh_AUserAnswerForAPublicSnapIsRecorded(t *testing.T) {
	h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

	_, results := h.refresh(t, install("install-0", "hello", "stable"), "", map[string]string{"Authorization": "Macaroon root=x"})
	_ = h.fetchBlob(t, results[0])

	sw.SetMode(offline.ModeOffline)

	// The user, another user, or a client not logged in, is offered the
	// same: the answer for a public snap does not depend on who asks.
	for _, headers := range []map[string]string{{"Authorization": "Macaroon root=x"}, {"Authorization": "Macaroon root=y"}, nil} {
		_, results = h.refresh(t, install("install-0", "hello", "stable"), "", headers)
		if len(results) != 1 || results[0]["result"] != "install" {
			t.Errorf("with %v: %v, want the install recorded from a logged-in user", headers, results)
		}
	}
}

func TestRefresh_AuthenticatedAnswersAreNotRecorded(t *testing.T) {
	private, unsaid := hello, hello
	private.private, unsaid.privacyUnsaid = true, true

	for name, c := range map[string]struct {
		snap    storedSnap
		headers map[string]string
	}{
		"a user, a private snap":               {private, map[string]string{"Authorization": "Macaroon root=x"}},
		"a user, a snap not said to be public": {unsaid, map[string]string{"Authorization": "Macaroon root=x"}},
		"a device on a brand store":            {hello, map[string]string{"Snap-Device-Authorization": "Macaroon root=x", "Snap-Device-Store": "brand"}},
	} {
		h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": c.snap})

		_, results := h.refresh(t, install("install-0", "hello", "stable"), "", c.headers)
		_ = h.fetchBlob(t, results[0])

		sw.SetMode(offline.ModeOffline)

		for _, headers := range []map[string]string{c.headers, nil} {
			_, results = h.refresh(t, install("install-0", "hello", "stable"), "", headers)
			if len(results) != 1 || results[0]["result"] != "error" {
				t.Errorf("%s: with %v: results = %v, want nothing recorded", name, headers, results)
			}
		}
	}
}

// TestRefresh_TheAssertionsOfARecordedSnapAreFetchedAhead confirms that
// recording an install fetches the assertions that vouch for the snap,
// which snapd asks for only when it does not have them, as for a snap it
// installed before it used the proxy, so that the snap installs offline.
func TestRefresh_TheAssertionsOfARecordedSnapAreFetchedAhead(t *testing.T) {
	for name, headers := range map[string]map[string]string{
		"anonymous": nil,
		"a user":    {"Authorization": "Macaroon root=x"},
	} {
		synctest.Test(t, func(t *testing.T) {
			bare := hello
			bare.noAssertions = true

			h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": bare})

			var formats sync.Map

			for path, text := range chainAssertions(t, bare) {
				h.handleCounting(snap.PathAssertionsPrefix+path, func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != "" {
						t.Errorf("%s: fetched ahead with the user's macaroon", path)
					}

					formats.Store(path, r.URL.Query().Get("max-format"))
					w.Header().Set("Content-Type", "application/x.ubuntu.assertion")
					_, _ = io.WriteString(w, text)
				})
			}

			_, results := h.refresh(t, install("install-0", "hello", "stable"), "", headers)
			_ = h.fetchBlob(t, results[0])

			// snapd has its answer before the assertions are fetched.
			synctest.Wait()

			for path := range chainAssertions(t, bare) {
				want := strconv.Itoa(snap.MaxSupportedFormats[strings.SplitN(path, "/", 2)[0]])

				if got, _ := formats.Load(path); got != want {
					t.Errorf("%s: %s fetched with max-format %v, want %s", name, path, got, want)
				}
			}

			sw.SetMode(offline.ModeOffline)

			_, results = h.refresh(t, install("install-0", "hello", "stable"), "", headers)
			if len(results) != 1 || results[0]["result"] != "install" {
				t.Errorf("%s: offline: %v, want the install, its assertions fetched ahead", name, results)
			}
		})
	}
}

// TestRefresh_SnapdIsAnsweredBeforeTheAssertionsAreFetched confirms the
// fetch ahead does not hold up the answer: a refresh of many snaps whose
// assertions are not cached would otherwise wait for all of them.
func TestRefresh_SnapdIsAnsweredBeforeTheAssertionsAreFetched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bare := hello
		bare.noAssertions = true

		h, _, _ := newRefreshStore(t, map[string]storedSnap{"hello": bare})
		release := make(chan struct{})

		for path := range chainAssertions(t, bare) {
			h.handleCounting(snap.PathAssertionsPrefix+path, func(w http.ResponseWriter, _ *http.Request) {
				<-release
				http.NotFound(w, nil)
			})
		}

		answered := make(chan struct{})

		go func() {
			_, _ = h.refresh(t, install("install-0", "hello", "stable"), "", nil)

			close(answered)
		}()

		synctest.Wait()

		select {
		case <-answered:
		default:
			t.Error("the refresh is not answered while its assertions are fetched")
		}

		close(release)
		synctest.Wait()
	})
}

// TestRefresh_TheLogLineSaysWhatWasFetchedAhead confirms the refresh's
// access-log line, written once the fetch ahead is over, says how many
// assertions it fetched and how many snaps still lack some: a test, or a
// reader, waits for that line to know the fetch ahead is done.
func TestRefresh_TheLogLineSaysWhatWasFetchedAhead(t *testing.T) {
	bare := hello
	bare.noAssertions = true

	h, _, _ := newRefreshStore(t, map[string]storedSnap{"hello": bare})
	buf, srv := logged(t, h)

	for path, text := range chainAssertions(t, bare) {
		if strings.HasPrefix(path, "account/") {
			continue // the store does not have it: the chain stays incomplete
		}

		h.handleCounting(snap.PathAssertionsPrefix+path, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, text)
		})
	}

	body := fmt.Sprintf(`{"context":[],"actions":[%s],"fields":%s}`, install("install-0", "hello", "stable"), refreshFields)

	client := srv.Client() // which also sets srv.URL

	req, err := http.NewRequest(http.MethodPost, srv.URL+refreshPath, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}

	for k, v := range refreshHeaders {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	srv.Close() // waits for the handler, and so for its log line

	var line string

	for _, l := range strings.Split(buf.String(), "\n") {
		if strings.Contains(l, "url="+refreshPath) {
			line = l
		}
	}

	// snap-revision and snap-declaration fetched; account missing, so
	// account-key (its prerequisite comes first) is never reached.
	if !strings.Contains(line, " assertions_fetched=2 chains_incomplete=1") {
		t.Errorf("refresh log line %q, want assertions_fetched=2 chains_incomplete=1", line)
	}
}

// TestRefresh_AssertionsCachedAreNotFetchedAgain confirms the assertions
// already cached are not fetched again when an install is recorded.
func TestRefresh_AssertionsCachedAreNotFetchedAgain(t *testing.T) {
	h, _, _ := newRefreshStore(t, map[string]storedSnap{"hello": hello})

	for path := range chainAssertions(t, hello) {
		h.handleCounting(snap.PathAssertionsPrefix+path, func(w http.ResponseWriter, _ *http.Request) {
			t.Errorf("%s fetched, though cached", path)
		})
	}

	_, _ = h.refresh(t, install("install-0", "hello", "stable"), "", nil)
}

func TestRefresh_StoreOverloadedAnswersFromTheRecordButOnlyWhenTheStoreFails(t *testing.T) {
	h, rs, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

	_, results := h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	_ = h.fetchBlob(t, results[0])

	// Never: the store's failure is the client's.
	rs.down.Store(true)

	if resp, _ := h.refresh(t, install("install-0", "hello", "stable"), "", nil); resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("never: %d, want the store's 500 relayed", resp.StatusCode)
	}

	sw.SetMode(offline.ModeStoreOverloaded)

	resp, results := h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	if resp.StatusCode != http.StatusOK || len(results) != 1 || results[0]["result"] != "install" || resp.Header.Get("X-Pkgproxy-Synthesised") != "store-overloaded" {
		t.Errorf("store-overloaded and failing: %d %v %v, want the recorded install", resp.StatusCode, results, resp.Header)
	}

	// With an action the record cannot answer, the store's failure is
	// what the client hears, so that snapd retries it, as it does a 5xx,
	// rather than taking an error result of its own as final.
	for name, actions := range map[string]string{
		"nothing recorded":       install("install-0", "unknown", "stable"),
		"one of two is recorded": install("install-0", "hello", "stable") + "," + install("install-1", "unknown", "stable"),
	} {
		resp, _ := h.refresh(t, actions, "", nil)
		if resp.StatusCode != http.StatusInternalServerError {
			t.Errorf("%s: %d, want the store's 500 relayed", name, resp.StatusCode)
		}
	}

	// Recovered: the store is asked again, not the record. (The failures
	// above opened the breaker; changing the mode forgets it.)
	rs.down.Store(false)
	sw.SetMode(offline.ModeNever)
	sw.SetMode(offline.ModeStoreOverloaded)

	before := h.hitCount(refreshPath)

	for range 4 {
		h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	}

	if got := h.hitCount(refreshPath) - before; got == 0 {
		t.Error("the store was not asked once it recovered")
	}
}

func TestRefresh_UnparsableBodyIsStillRelayed(t *testing.T) {
	h, _, _ := newRefreshStore(t, nil)

	h.mux.HandleFunc("/v2/snaps/odd", func(http.ResponseWriter, *http.Request) {})

	resp := h.do(t, http.MethodPost, refreshPath, []byte(`not json`), refreshHeaders)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want the store's answer relayed", resp.StatusCode)
	}
}

func TestRefresh_AnInstallThatWouldFailHalfwayIsNotOffered(t *testing.T) {
	bare := hello
	bare.noAssertions = true

	h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": bare})

	_, results := h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	_ = h.fetchBlob(t, results[0])

	sw.SetMode(offline.ModeOffline)

	_, results = h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	if len(results) != 1 || results[0]["result"] != "error" {
		t.Fatalf("results = %v, want an error: the blob is cached but the assertions that vouch for it are not", results)
	}

	if msg := results[0]["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "snap-revision") || !strings.Contains(msg, "is not cached") {
		t.Errorf("message = %q, want the missing assertion named", msg)
	}

	// Once a client has installed it through the proxy, the assertions
	// are cached, and the next install is offered.
	seedChain(t, h, hello)

	_, results = h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	if len(results) != 1 || results[0]["result"] != "install" {
		t.Errorf("with the assertions cached: %v, want the install", results)
	}
}

// TestRefresh_ChannelsAreKeyedAsSent confirms "stable" is not
// "latest/stable": snapd says it supports default tracks, and the store
// reads a channel without a track as one of the snap's default track, so
// the answer to one is not the answer to the other.
func TestRefresh_ChannelsAreKeyedAsSent(t *testing.T) {
	h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

	_, results := h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	_ = h.fetchBlob(t, results[0])

	sw.SetMode(offline.ModeOffline)

	for channel, want := range map[string]string{"stable": "install", "": "install", "latest/stable": "error", "stable/branch": "error"} {
		_, results := h.refresh(t, install("install-0", "hello", channel), "", nil)
		if len(results) != 1 || results[0]["result"] != want {
			t.Errorf("channel %q: %v, want %s", channel, results, want)
		}
	}
}

func TestRefresh_WhatSnapdSaysItSupportsIsPartOfTheScope(t *testing.T) {
	h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

	_, results := h.refresh(t, install("install-0", "hello", "stable"), "", map[string]string{"Snap-Device-Capabilities": "default-tracks"})
	_ = h.fetchBlob(t, results[0])

	sw.SetMode(offline.ModeOffline)

	for headers, want := range map[string]string{"default-tracks": "install", "": "error"} {
		_, results := h.refresh(t, install("install-0", "hello", "stable"), "", map[string]string{"Snap-Device-Capabilities": headers})
		if len(results) != 1 || results[0]["result"] != want {
			t.Errorf("capabilities %q: %v, want %s", headers, results, want)
		}
	}
}

// TestRefresh_CohortsAndValidationSetsAreNeverRecordedOrAnswered confirms
// an action with a condition that changes which revision the store picks
// is not recorded, so it cannot become the answer to a plain one, and is
// not answered from the record of one.
func TestRefresh_CohortsAndValidationSetsAreNeverRecordedOrAnswered(t *testing.T) {
	constrained := map[string]string{
		"cohort":            `{"action":"install","instance-key":"install-0","name":"hello","channel":"stable","cohort-key":"c0h0rt","epoch":null}`,
		"ignore-validation": `{"action":"install","instance-key":"install-0","name":"hello","channel":"stable","ignore-validation":true,"epoch":null}`,
		"validation-sets":   `{"action":"install","instance-key":"install-0","name":"hello","channel":"stable","validation-sets":[["16","acct","set","1"]],"epoch":null}`,
	}

	for name, action := range constrained {
		h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

		// Only the constrained action was ever asked, and its blob cached.
		_, results := h.refresh(t, action, "", nil)
		_ = h.fetchBlob(t, results[0])

		sw.SetMode(offline.ModeOffline)

		if _, results = h.refresh(t, action, "", nil); len(results) != 1 || results[0]["result"] != "error" {
			t.Errorf("%s: %v, want a constrained action not answered offline", name, results)
		}

		if _, results = h.refresh(t, install("install-1", "hello", "stable"), "", nil); len(results) != 1 || results[0]["result"] != "error" {
			t.Errorf("%s: %v, want nothing recorded from a constrained action for a plain one", name, results)
		}
	}

	// A refresh of a snap in a cohort or validation set, by its context.
	for name, ctxExtra := range map[string]string{"cohort": `"cohort-key":"c0h0rt"`, "validation-sets": `"validation-sets":[["16","acct","set","1"]]`} {
		h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

		a := `{"action":"refresh","instance-key":"helloid","snap-id":"helloid"}`
		c := fmt.Sprintf(`{"snap-id":"helloid","instance-key":"helloid","revision":41,"tracking-channel":"stable","epoch":%s,%s}`, hello.epoch, ctxExtra)

		_, results := h.refresh(t, a, c, nil)
		_ = h.fetchBlob(t, results[0])

		sw.SetMode(offline.ModeOffline)

		if _, results = h.refresh(t, a, c, nil); len(results) != 1 || results[0]["result"] != "error" {
			t.Errorf("refresh with %s: %v, want it not recorded nor answered", name, results)
		}
	}
}

func TestRefresh_DeltasAreNotOfferedOffline(t *testing.T) {
	withDelta := hello
	withDelta.withDelta = true

	h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": withDelta})

	_, results := h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	if deltas := results[0]["snap"].(map[string]any)["download"].(map[string]any)["deltas"].([]any); len(deltas) != 1 {
		t.Fatalf("online deltas = %v, want the store's to be relayed", deltas)
	}

	_ = h.fetchBlob(t, results[0])

	sw.SetMode(offline.ModeOffline)

	_, results = h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	if len(results) != 1 || results[0]["result"] != "install" {
		t.Fatalf("offline: %v", results)
	}

	if deltas := results[0]["snap"].(map[string]any)["download"].(map[string]any)["deltas"].([]any); len(deltas) != 0 {
		t.Errorf("offline deltas = %v, want none: snapd would try one and retry it for a minute and a half", deltas)
	}
}

// TestAssertionFormat confirms an assertion is fetched ahead with the
// max-format snapd asks for it with, so that it is cached under the key
// snapd looks for: snapd names in a refresh's assertion-max-formats only
// the types it supports above 0, and sends the map at all only with
// assertions to resolve, so a plain install says nothing.
func TestAssertionFormat(t *testing.T) {
	h := newTestHarness(t)

	for _, c := range []struct {
		maxFormats map[string]int
		typ        string
		want       int
	}{
		{map[string]int{"snap-declaration": 6}, "snap-declaration", 6},
		{map[string]int{"snap-declaration": 6}, "snap-revision", 0},
		{nil, "snap-declaration", 7},
		{nil, "account-key", 1},
		{nil, "snap-revision", 0},
	} {
		if got := h.handler.assertionFormat(c.maxFormats, c.typ); got != c.want {
			t.Errorf("assertionFormat(%v, %s) = %d, want %d", c.maxFormats, c.typ, got, c.want)
		}
	}

	// What a client asks with is what the next one will.
	h.handleCounting("/v2/assertions/snap-declaration/16/x", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "type: snap-declaration\n\nX")
	})

	_, _ = h.get(t, "/v2/assertions/snap-declaration/16/x?max-format=5", nil)

	if got := h.handler.assertionFormat(nil, "snap-declaration"); got != 5 {
		t.Errorf("after a client asked with max-format=5: %d, want 5", got)
	}
}
