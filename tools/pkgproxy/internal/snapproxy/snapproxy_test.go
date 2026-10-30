// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"bytes"
	"context"
	"crypto/sha3"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/store"
	"gitlab.com/zygoon/pkgproxy/internal/store/fslocal"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// testHarness wires a Handler up to a fake real-store httptest.Server the
// way a real deployment wires it between snapd (via SNAPPY_FORCE_API_URL)
// and api.snapcraft.io — simpler than internal/proxy's harness since
// there's exactly one fixed upstream, no forward-proxy/fake-DNS trick
// needed. Both servers live on httptest's in-memory network, so a harness
// made inside a synctest bubble runs entirely in it; their clients send
// every request to them, whatever host it names.
type testHarness struct {
	t        *testing.T
	mux      *http.ServeMux
	storeSrv *httptest.Server
	snapSrv  *httptest.Server
	client   *http.Client
	handler  *Handler
	hits     map[string]*int64
	hitsMu   sync.Mutex
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	h := &testHarness{t: t, mux: http.NewServeMux(), hits: map[string]*int64{}}
	h.storeSrv = httptest.NewTestServer(t, h.mux)
	storeTransport := h.storeSrv.Client().Transport

	storeURL, err := url.Parse(h.storeSrv.URL)
	if err != nil {
		t.Fatal(err)
	}

	h.handler = &Handler{
		Store:     memstore.New(),
		StoreURL:  storeURL,
		Transport: storeTransport,
	}
	h.snapSrv = httptest.NewTestServer(t, h.handler)
	h.client = h.snapSrv.Client()

	return h
}

// handleCounting registers a handler at pattern on the fake upstream
// mux, incrementing a hit counter before delegating to fn.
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

func (h *testHarness) do(t *testing.T, method, path string, body []byte, headers map[string]string) *http.Response {
	t.Helper()

	var reqBody io.Reader
	if body != nil {
		reqBody = bytes.NewReader(body)
	}

	req, err := http.NewRequest(method, h.snapSrv.URL+path, reqBody)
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

func sha384Hex(b []byte) string {
	sum := sha3.Sum384(b)
	return hex.EncodeToString(sum[:])
}

// jsonEqual compares two JSON documents structurally rather than
// byte-for-byte: the rewrite pipeline round-trips every JSON response
// through json.Unmarshal/json.Marshal (needed to walk and rewrite
// embedded URLs), and Go's encoding/json sorts object keys on marshal,
// so a rewritten body is never byte-identical to the origin's even when
// unchanged aside from the rewrite itself — see rewrite.go's doc comment.
func jsonEqual(t *testing.T, got, want []byte) bool {
	t.Helper()

	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not valid JSON: %v", err)
	}

	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want is not valid JSON: %v", err)
	}

	return reflect.DeepEqual(g, w)
}

// TestRefresh_RewritesDownloadURLAndCachesBlob exercises the core
// end-to-end flow: a relayed POST /v2/snaps/refresh response has its
// embedded download.url rewritten to point back at this handler; fetching
// that rewritten URL fetches-verifies-caches the blob from its real
// origin URL; a second fetch is served from cache with no further origin
// hit.
func TestRefresh_RewritesDownloadURLAndCachesBlob(t *testing.T) {
	h := newTestHarness(t)
	blobContent := []byte("synthetic .snap blob content")
	blobHash := sha384Hex(blobContent)

	h.handleCounting("/v2/snaps/refresh", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"results":[{"result":"refresh","snap-id":"abc","name":"hello",`+
			`"snap":{"revision":10,"download":{"url":%q,"sha3-384":%q,"size":%d,"deltas":[{"format":"xdelta3","url":%q,"sha3-384":%q,"size":%d}]}}}]}`,
			h.storeSrv.URL+"/real-cdn/hello_10.snap", blobHash, len(blobContent),
			h.storeSrv.URL+"/real-cdn/hello_9_10.delta", sha384Hex([]byte("delta")), len("delta"))
	})
	h.handleCounting("/real-cdn/hello_10.snap", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(blobContent)
	})

	resp := h.do(t, http.MethodPost, "/v2/snaps/refresh", []byte(`{"context":[],"actions":[]}`), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh: status = %d", resp.StatusCode)
	}

	var decoded map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	results := decoded["results"].([]any)
	result := results[0].(map[string]any)
	snapObj := result["snap"].(map[string]any)
	download := snapObj["download"].(map[string]any)
	wantURL := h.snapSrv.URL + "/v2/download/sha3-384/" + blobHash

	if download["url"] != wantURL {
		t.Fatalf("rewritten download url = %v, want %v", download["url"], wantURL)
	}

	deltas := download["deltas"].([]any)
	wantDelta := h.snapSrv.URL + "/v2/download/sha3-384/" + sha384Hex([]byte("delta"))

	if got := deltas[0].(map[string]any)["url"]; got != wantDelta {
		t.Errorf("rewritten delta url = %v, want %v", got, wantDelta)
	}

	// Fetch the rewritten URL: cache miss, fetches from the real origin
	// URL, verifies the hash, caches.
	resp = h.do(t, http.MethodGet, "/v2/download/sha3-384/"+blobHash, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("blob fetch: status = %d", resp.StatusCode)
	}

	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body) != string(blobContent) {
		t.Fatalf("blob body = %q, want %q", body, blobContent)
	}

	if h.hitCount("/real-cdn/hello_10.snap") != 1 {
		t.Fatalf("expected exactly one origin hit for the blob so far")
	}

	// Second fetch: served from cache, no additional origin hit.
	resp = h.do(t, http.MethodGet, "/v2/download/sha3-384/"+blobHash, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cached blob fetch: status = %d", resp.StatusCode)
	}

	body2 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body2) != string(blobContent) {
		t.Fatalf("cached blob body = %q, want %q", body2, blobContent)
	}

	if got := h.hitCount("/real-cdn/hello_10.snap"); got != 1 {
		t.Fatalf("origin hit count = %d after cache hit, want 1", got)
	}
}

// TestDownload_HeadersSentBeforeBodyCompletes is a regression test for a
// real failure (2026-08-19): snapd's own HTTP client gave up "awaiting
// response headers" while pkgproxy was still buffering an entire large
// blob to disk (fetch, hash, commit) before writing anything at all to
// the client. This confirms response headers — status and a correct
// Content-Length, from the pending record's size field — arrive before
// the origin fetch finishes, not after: the origin handler blocks until
// explicitly released, so the client only sees headers this quickly if
// serveDownloadStreaming sent them upfront rather than waiting for the
// fetch to complete.
func TestDownload_HeadersSentBeforeBodyCompletes(t *testing.T) {
	h := newTestHarness(t)
	blobContent := []byte("content used only to compute a hash for this test")
	blobHash := sha384Hex(blobContent)

	release := make(chan struct{})

	h.handleCounting("/v2/snaps/refresh", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"results":[{"snap":{"download":{"url":%q,"sha3-384":%q,"size":%d}}}]}`,
			h.storeSrv.URL+"/real-cdn/slow.snap", blobHash, len(blobContent))
	})
	h.handleCounting("/real-cdn/slow.snap", func(w http.ResponseWriter, r *http.Request) {
		<-release // simulates a slow/large origin fetch still in flight

		_, _ = w.Write(blobContent)
	})

	resp := h.do(t, http.MethodPost, "/v2/snaps/refresh", []byte(`{}`), nil)
	_ = resp.Body.Close()

	req, err := http.NewRequest(http.MethodGet, h.snapSrv.URL+"/v2/download/sha3-384/"+blobHash, nil)
	if err != nil {
		t.Fatal(err)
	}

	headersCh := make(chan *http.Response, 1)

	go func() {
		resp, err := h.client.Do(req)
		if err != nil {
			return
		}
		headersCh <- resp
	}()

	select {
	case resp := <-headersCh:
		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d", resp.StatusCode)
		}

		if got := resp.Header.Get("Content-Length"); got != strconv.Itoa(len(blobContent)) {
			t.Errorf("Content-Length = %q, want %d", got, len(blobContent))
		}

		close(release)

		body := mustReadAll(t, resp.Body)
		_ = resp.Body.Close()

		if string(body) != string(blobContent) {
			t.Errorf("body = %q, want %q", body, blobContent)
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("response headers were not received promptly — origin fetch is blocking header delivery again")
	}
}

// TestDownload_HashMismatchNotCached confirms a blob whose bytes don't
// match the hash promised in the rewritten refresh/info/find response is
// not cached, and the client still gets a best-effort answer (the
// origin's actual bytes) rather than an error. actualContent is the same
// length as the declared size — a realistic mismatch (corrupted bytes,
// not a different-length payload): the streaming download path declares
// Content-Length from the (trusted) size field before it has any actual
// bytes to check, so a real *length* mismatch would surface as an HTTP
// protocol error instead, a different scenario this test isn't about.
func TestDownload_HashMismatchNotCached(t *testing.T) {
	h := newTestHarness(t)
	promisedHash := sha384Hex([]byte("the content the hash actually matches!"))
	actualContent := []byte("a completely different payload, same length!")

	h.handleCounting("/v2/snaps/refresh", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"results":[{"snap":{"download":{"url":%q,"sha3-384":%q,"size":%d}}}]}`,
			h.storeSrv.URL+"/real-cdn/bad.snap", promisedHash, len(actualContent))
	})
	h.handleCounting("/real-cdn/bad.snap", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(actualContent)
	})

	resp := h.do(t, http.MethodPost, "/v2/snaps/refresh", []byte(`{}`), nil)
	_ = resp.Body.Close()

	resp = h.do(t, http.MethodGet, "/v2/download/sha3-384/"+promisedHash, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (client still gets the origin's response)", resp.StatusCode)
	}

	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body) != string(actualContent) {
		t.Fatalf("client should receive the origin's actual bytes unmodified; got %q", body)
	}

	if _, err := h.handler.Store.Stat(t.Context(), "sha3-384/"+promisedHash); err == nil {
		t.Fatal("mismatched blob content must not be cached, but Stat found an entry")
	}
}

// TestAssertion_CachedPerType confirms a snap-revision, keyed by the
// hash of its blob and never re-issued, is cached for good, and that an
// account-key, which the store re-issues with a higher revision (its own
// signing key is at revision 2), is fetched again once its TTL is over, so
// that the newer revision reaches clients.
func TestAssertion_CachedPerType(t *testing.T) {
	for _, c := range []struct {
		assertionType string
		wantHits      int64
	}{
		{"snap-revision", 1},
		{"account-key", 2},
	} {
		h := newTestHarness(t)
		path := "/v2/assertions/" + c.assertionType + "/some-key"

		var revision atomic.Int32

		h.handleCounting(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/x.ubuntu.assertion")
			_, _ = fmt.Fprintf(w, "type: %s\nrevision: %d\n\nBODY\n", c.assertionType, revision.Add(1))
		})

		var now atomic.Int64

		now.Store(time.Now().UnixNano())

		h.handler.Now = func() time.Time { return time.Unix(0, now.Load()) }

		if resp, body := h.get(t, path, nil); resp.StatusCode != http.StatusOK || !strings.Contains(body, "revision: 1") {
			t.Fatalf("%s: first fetch: %d %q", c.assertionType, resp.StatusCode, body)
		}

		// Well past any TTL.
		now.Add(int64(24 * time.Hour))

		_, body := h.get(t, path, nil)

		if got := h.hitCount(path); got != c.wantHits {
			t.Errorf("%s: origin hits after a day = %d, want %d", c.assertionType, got, c.wantHits)
		}

		if want := fmt.Sprintf("revision: %d", c.wantHits); !strings.Contains(body, want) {
			t.Errorf("%s: served %q after a day, want %s", c.assertionType, body, want)
		}
	}
}

// TestInfo_RevalidatesAfterTTL confirms a snap-info response is served
// from cache within RevalidateTTL and re-fetched after it expires, the
// same TTL model proxy.serveCached uses for apt's dists/**.
func TestInfo_RevalidatesAfterTTL(t *testing.T) {
	h := newTestHarness(t)
	v1 := []byte(`{"name":"hello","snap-id":"abc","revision":1}`)
	v2 := []byte(`{"name":"hello","snap-id":"abc","revision":2}`)

	var current atomic.Pointer[[]byte]

	current.Store(&v1)
	h.handleCounting("/v2/snaps/info/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(*current.Load())
	})

	var now atomic.Int64

	now.Store(time.Now().UnixNano())

	h.handler.Now = func() time.Time { return time.Unix(0, now.Load()) }
	h.handler.RevalidateTTL = time.Minute

	resp := h.do(t, http.MethodGet, "/v2/snaps/info/hello", nil, nil)
	body1 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if !jsonEqual(t, body1, v1) {
		t.Fatalf("body1 = %s, want %s", body1, v1)
	}

	if h.hitCount("/v2/snaps/info/hello") != 1 {
		t.Fatal("expected exactly one origin hit after the first fetch")
	}

	// Still inside the TTL: served from cache.
	resp = h.do(t, http.MethodGet, "/v2/snaps/info/hello", nil, nil)
	_ = resp.Body.Close()

	if h.hitCount("/v2/snaps/info/hello") != 1 {
		t.Fatal("expected no origin hit while inside the TTL")
	}

	// Past the TTL, and the content changed: must re-fetch and re-cache.
	current.Store(&v2)
	now.Add(int64(2 * time.Minute))

	resp = h.do(t, http.MethodGet, "/v2/snaps/info/hello", nil, nil)
	body2 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if !jsonEqual(t, body2, v2) {
		t.Fatalf("body2 = %s, want %s (updated content)", body2, v2)
	}

	if got := h.hitCount("/v2/snaps/info/hello"); got != 2 {
		t.Fatalf("origin hit count = %d, want 2 (the TTL-triggered re-fetch)", got)
	}
}

// TestInfo_QueryParamsAreNotCollapsed confirms two info requests for the
// same snap name but different query parameters (e.g. different
// channel=) are cached as separate entries, not collapsed onto one key —
// a real /code-review finding: the query string was originally dropped
// entirely when building the cache key.
func TestInfo_QueryParamsAreNotCollapsed(t *testing.T) {
	h := newTestHarness(t)
	stable := []byte(`{"name":"hello","channel":"stable"}`)
	edge := []byte(`{"name":"hello","channel":"edge"}`)

	h.handleCounting("/v2/snaps/info/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Query().Get("channel") == "edge" {
			_, _ = w.Write(edge)
		} else {
			_, _ = w.Write(stable)
		}
	})

	resp := h.do(t, http.MethodGet, "/v2/snaps/info/hello?channel=stable", nil, nil)
	body1 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if !jsonEqual(t, body1, stable) {
		t.Fatalf("stable-channel body = %s, want %s", body1, stable)
	}

	resp = h.do(t, http.MethodGet, "/v2/snaps/info/hello?channel=edge", nil, nil)
	body2 := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if !jsonEqual(t, body2, edge) {
		t.Fatalf("edge-channel body = %s, want %s (query params must not collapse onto one cache key)", body2, edge)
	}

	if got := h.hitCount("/v2/snaps/info/hello"); got != 2 {
		t.Fatalf("origin hit count = %d, want 2 (one per distinct query string)", got)
	}
}

// TestFind_MalformedJSONFailsOpen confirms a response claiming
// Content-Type: application/json but carrying a body that doesn't
// actually parse as JSON is relayed to the client unmodified rather than
// failing the request.
func TestFind_MalformedJSONFailsOpen(t *testing.T) {
	h := newTestHarness(t)

	const malformed = "this is not valid json"

	h.handleCounting("/v2/snaps/find", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(malformed))
	})

	resp := h.do(t, http.MethodGet, "/v2/snaps/find?q=hello", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if string(body) != malformed {
		t.Fatalf("body = %q, want the original unmodified bytes %q", body, malformed)
	}
}

// TestInfoKey_LongQueryStaysWithinFilenameLimit guards a real bug found
// against a live pkgproxy instance (gitlab.com/zygoon/pkgproxy#20): a
// real `snap info <name>` request always sends a canonical ~26-name
// "fields=" query parameter, which — appended raw to the snap name as a
// single filesystem path component (see infoKey/fslocal.objectPath) —
// comfortably exceeds ext4/tmpfs's 255-byte NAME_MAX, so the key must
// stay short (here: well under half that) regardless of how large a
// caller's query string is.
func TestInfoKey_LongQueryStaysWithinFilenameLimit(t *testing.T) {
	// The exact field list a real snapd sends, reproduced from a live
	// capture — see the bug report.
	const realSnapdFields = "architectures,base,confinement,links,contact,created-at,description,download,epoch,license,name,prices,private,publisher,revision,snap-id,summary,title,type,version,website,store-url,resources,media,common-ids,categories"

	query := url.Values{}
	query.Set("architecture", "amd64")
	query.Set("fields", realSnapdFields)

	key := infoKey("go", query, nil)

	lastSegment := key
	if i := strings.LastIndex(key, "/"); i >= 0 {
		lastSegment = key[i+1:]
	}

	const posixNameMax = 255
	if len(lastSegment) >= posixNameMax {
		t.Fatalf("infoKey's last path segment is %d bytes (key=%q), want well under %d (POSIX NAME_MAX)", len(lastSegment), key, posixNameMax)
	}
}

// TestInfoKey_DistinctQueriesStayDistinct confirms hashing the query
// suffix (see hashExtra) doesn't accidentally collapse genuinely
// different requests onto the same cache key — the same property
// TestInfo_QueryParamsAreNotCollapsed already guards end to end, checked
// directly here at the key-construction level.
func TestInfoKey_DistinctQueriesStayDistinct(t *testing.T) {
	stable := infoKey("hello", url.Values{"channel": {"stable"}}, nil)
	edge := infoKey("hello", url.Values{"channel": {"edge"}}, nil)
	bare := infoKey("hello", url.Values{}, nil)

	if stable == edge {
		t.Fatalf("infoKey collapsed distinct channel= queries onto the same key %q", stable)
	}

	if stable == bare || edge == bare {
		t.Fatalf("infoKey collapsed a query-bearing request onto the same key as the bare request")
	}
}

// TestInfo_RealFilesystemStoreLongQueryDoesNotFail is the end-to-end
// regression test for gitlab.com/zygoon/pkgproxy#20: unlike every other
// test in this file (memstore, no filesystem involved), this wires the
// handler to a real fslocal.Store — the only way to reproduce the actual
// failure, which was an OS-level "file name too long" error, not
// anything memstore's plain map could ever surface. The parent
// "objects/info" directory is created up front (a Commit for an
// unrelated, short-keyed entry) to match the real failure's precondition
// exactly: it only manifested once that directory already existed, which
// happens immediately in steady-state real-world use.
func TestInfo_RealFilesystemStoreLongQueryDoesNotFail(t *testing.T) {
	st, err := fslocal.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	seedKey := infoKey("some-other-snap", url.Values{}, nil)

	w, err := st.Create(t.Context(), seedKey)
	if err != nil {
		t.Fatal(err)
	}

	if err := w.Commit(t.Context(), store.ObjectMeta{StoredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	storeSrv := httptest.NewServer(mux)
	t.Cleanup(storeSrv.Close)

	storeURL, err := url.Parse(storeSrv.URL)
	if err != nil {
		t.Fatal(err)
	}

	const realSnapdFields = "architectures,base,confinement,links,contact,created-at,description,download,epoch,license,name,prices,private,publisher,revision,snap-id,summary,title,type,version,website,store-url,resources,media,common-ids,categories"

	want := []byte(`{"name":"go","revision":11262}`)

	mux.HandleFunc("/v2/snaps/info/go", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(want)
	})

	handler := &Handler{Store: st, StoreURL: storeURL}
	snapSrv := httptest.NewServer(handler)
	t.Cleanup(snapSrv.Close)

	resp, err := http.Get(snapSrv.URL + "/v2/snaps/info/go?architecture=amd64&fields=" + url.QueryEscape(realSnapdFields))
	if err != nil {
		t.Fatal(err)
	}

	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s, want 200", resp.StatusCode, body)
	}

	if !jsonEqual(t, body, want) {
		t.Fatalf("body = %s, want %s", body, want)
	}
}

// TestDownload_SharedFetchOutlivesLeader: the client whose request
// started a streamed blob fetch hangs up halfway through the body;
// another client already waiting on the same fetch still gets the whole
// blob, and it is cached (gitlab.com/zygoon/pkgproxy#32).
func TestDownload_SharedFetchOutlivesLeader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)

		blobContent := bytes.Repeat([]byte("0123456789abcdef"), 1<<12)
		blobHash := sha384Hex(blobContent)
		half := len(blobContent) / 2

		halfway := make(chan struct{})
		release := make(chan struct{})

		h.handleCounting("/v2/snaps/refresh", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"results":[{"snap":{"download":{"url":%q,"sha3-384":%q,"size":%d}}}]}`,
				h.storeSrv.URL+"/real-cdn/big.snap", blobHash, len(blobContent))
		})
		h.handleCounting("/real-cdn/big.snap", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(blobContent[:half])
			_ = http.NewResponseController(w).Flush()

			close(halfway)
			<-release

			_, _ = w.Write(blobContent[half:])
		})

		resp := h.do(t, http.MethodPost, "/v2/snaps/refresh", []byte(`{}`), nil)
		_ = resp.Body.Close()

		blobURL := h.snapSrv.URL + "/v2/download/sha3-384/" + blobHash

		ctx, cancel := context.WithCancel(t.Context())

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, blobURL, nil)
		if err != nil {
			t.Fatal(err)
		}

		go func() {
			if resp, err := h.client.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}()

		<-halfway

		waiter := make(chan []byte, 1)

		go func() {
			resp, err := h.client.Get(blobURL)
			if err != nil {
				waiter <- nil

				return
			}

			defer func() { _ = resp.Body.Close() }()

			body, _ := io.ReadAll(resp.Body)
			waiter <- body
		}()

		// Let the waiter join the fetch, then hang up the leader and let the
		// proxy notice before the rest of the body arrives.
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(release)

		if got := <-waiter; !bytes.Equal(got, blobContent) {
			t.Errorf("waiter got %d bytes, want the whole %d-byte blob", len(got), len(blobContent))
		}

		if _, err := h.handler.Store.Stat(t.Context(), "sha3-384/"+blobHash); err != nil {
			t.Errorf("blob not cached after its leader hung up: %v", err)
		}

		if got := h.hitCount("/real-cdn/big.snap"); got != 1 {
			t.Errorf("origin hits = %d, want 1 (shared)", got)
		}
	})
}

// TestDownload_WaiterFollowsTheDownload: a client that asks for a blob
// while another client's download of it is still running gets the bytes
// as they arrive, not only once the whole blob is cached
// (gitlab.com/zygoon/pkgproxy#36).
func TestDownload_WaiterFollowsTheDownload(t *testing.T) {
	h := newTestHarness(t)

	blobContent := bytes.Repeat([]byte("0123456789abcdef"), 1<<12)
	blobHash := sha384Hex(blobContent)
	half := len(blobContent) / 2

	halfway := make(chan struct{})
	release := make(chan struct{})

	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	h.handleCounting("/v2/snaps/refresh", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"results":[{"snap":{"download":{"url":%q,"sha3-384":%q,"size":%d}}}]}`,
			h.storeSrv.URL+"/real-cdn/big.snap", blobHash, len(blobContent))
	})
	h.handleCounting("/real-cdn/big.snap", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(blobContent)))
		_, _ = w.Write(blobContent[:half])
		_ = http.NewResponseController(w).Flush()

		close(halfway)
		<-release

		_, _ = w.Write(blobContent[half:])
	})

	resp := h.do(t, http.MethodPost, "/v2/snaps/refresh", []byte(`{}`), nil)
	_ = resp.Body.Close()

	blobURL := h.snapSrv.URL + "/v2/download/sha3-384/" + blobHash

	first, err := h.client.Get(blobURL)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = first.Body.Close() }()

	<-halfway

	second, err := h.client.Get(blobURL)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = second.Body.Close() }()

	got := make([]byte, half)

	readHalf := make(chan error, 1)

	go func() {
		_, err := io.ReadFull(second.Body, got)
		readHalf <- err
	}()

	select {
	case err := <-readHalf:
		if err != nil {
			t.Fatalf("reading the first half: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second client got nothing while the download was running")
	}

	if !bytes.Equal(got, blobContent[:half]) {
		t.Fatal("the second client got the wrong first half")
	}

	close(release)

	rest, err := io.ReadAll(second.Body)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(append(got, rest...), blobContent) {
		t.Error("the second client did not get the whole blob")
	}

	if n := h.hitCount("/real-cdn/big.snap"); n != 1 {
		t.Errorf("origin hits = %d, want 1 (shared)", n)
	}
}
