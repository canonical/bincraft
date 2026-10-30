// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
)

// TestInfo_AuthenticatedRequestsBypassTheCache confirms that what the
// store answers a request that may be seen differently by who asks is
// neither served from the cache to the next client nor saved to it for the
// next client: a user's macaroon, or a device session on a brand store.
func TestInfo_AuthenticatedRequestsBypassTheCache(t *testing.T) {
	for name, headers := range map[string]map[string]string{
		"user":                    {"Authorization": "Macaroon root=x"},
		"device on a brand store": {"Snap-Device-Authorization": "Macaroon root=x", "Snap-Device-Store": "brand"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newTestHarness(t)

			h.handleCounting("/v2/snaps/info/secret", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")

				if r.Header.Get("Authorization") == "" && r.Header.Get("Snap-Device-Authorization") == "" {
					http.Error(w, `{"error-list":[{"code":"snap-not-found"}]}`, http.StatusNotFound)

					return
				}

				_, _ = w.Write([]byte(`{"name":"secret"}`))
			})

			for range 2 {
				resp := h.do(t, http.MethodGet, "/v2/snaps/info/secret", nil, headers)
				_ = resp.Body.Close()

				if resp.StatusCode != http.StatusOK {
					t.Fatalf("authenticated: status = %d, want 200", resp.StatusCode)
				}
			}

			if got := h.hitCount("/v2/snaps/info/secret"); got != 2 {
				t.Errorf("origin hits after two authenticated requests = %d, want 2 (not served from the cache)", got)
			}

			resp := h.do(t, http.MethodGet, "/v2/snaps/info/secret", nil, nil)
			_ = resp.Body.Close()

			if resp.StatusCode != http.StatusNotFound {
				t.Errorf("anonymous after authenticated: status = %d, want 404 (the authenticated response was cached)", resp.StatusCode)
			}
		})
	}
}

// TestInfo_ADeviceSessionOnThePublicStoreIsCached confirms the opposite: a
// device that registered a serial sends its session on every request, and
// on the public store that must not keep a cache from working.
func TestInfo_ADeviceSessionOnThePublicStoreIsCached(t *testing.T) {
	for _, store := range []string{"", "ubuntu"} {
		h := newTestHarness(t)

		h.handleCounting("/v2/snaps/info/hello", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"hello"}`))
		})

		headers := map[string]string{"Snap-Device-Authorization": "Macaroon root=x"}
		if store != "" {
			headers["Snap-Device-Store"] = store
		}

		for range 3 {
			resp := h.do(t, http.MethodGet, "/v2/snaps/info/hello", nil, headers)
			_ = resp.Body.Close()
		}

		if got := h.hitCount("/v2/snaps/info/hello"); got != 1 {
			t.Errorf("store %q: origin hits = %d, want 1", store, got)
		}
	}
}

func TestInfoKey_HeadersThatChangeTheResponseChangeTheKey(t *testing.T) {
	bare := infoKey("hello", url.Values{}, http.Header{})

	for _, header := range []string{"Snap-Device-Architecture", "Snap-Classic", "Snap-Accept-Delta-Format", "Snap-Device-Store", "Snap-Device-Series"} {
		value := "value"
		if header == "Snap-Device-Series" {
			value = "18"
		}

		if got := infoKey("hello", url.Values{}, http.Header{header: {value}}); got == bare {
			t.Errorf("%s does not change the key %q", header, bare)
		}
	}

	if got := infoKey("hello", url.Values{}, http.Header{"Snap-Device-Series": {"16"}, "Snap-Device-Store": {"ubuntu"}}); got != bare {
		t.Errorf("default series and store changed the key: %q, want %q", got, bare)
	}
}

// TestRelay_CompressedStoreResponseIsStillRewritten confirms the client's
// Accept-Encoding is not passed on: a gzip body relayed unread could not
// be parsed, so its CDN URLs would reach the client unrewritten.
func TestRelay_CompressedStoreResponseIsStillRewritten(t *testing.T) {
	h := newTestHarness(t)

	h.handleCounting("/v2/snaps/find", func(w http.ResponseWriter, r *http.Request) {
		body := `{"results":[{"name":"hello","snap":{"download":{"url":"https://cdn.example/x","sha3-384":"abcd","size":1}}}]}`

		w.Header().Set("Content-Type", "application/json")

		if r.Header.Get("Accept-Encoding") == "" || r.Header.Get("Accept-Encoding") == "identity" {
			_, _ = w.Write([]byte(body))

			return
		}

		var buf bytes.Buffer

		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write([]byte(body))
		_ = zw.Close()

		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(buf.Bytes())
	})

	resp := h.do(t, http.MethodGet, "/v2/snaps/find?q=hello", nil, map[string]string{"Accept-Encoding": "gzip"})
	body := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if want := h.snapSrv.URL + "/v2/download/sha3-384/abcd"; !bytes.Contains(body, []byte(want)) {
		t.Errorf("body = %s, want the download URL rewritten to %s", body, want)
	}
}

// TestCacheable_AUserAnswerShowingOnlyPublicSnapsIsCached confirms a
// logged-in user's info and find are cached, and given to anyone, when the
// store says every snap they show is public: most desktops are logged in,
// and would otherwise never find anything again offline.
func TestCacheable_AUserAnswerShowingOnlyPublicSnapsIsCached(t *testing.T) {
	for _, c := range []struct{ path, target, body string }{
		{"/v2/snaps/info/hello", "/v2/snaps/info/hello", `{"name":"hello","snap":{"name":"hello","private":false}}`},
		{"/v2/snaps/find", "/v2/snaps/find?q=hello", `{"results":[{"name":"hello","snap":{"private":false}},{"name":"hello-world","snap":{"private":false}}]}`},
		{"/v2/snaps/find", "/v2/snaps/find?q=nothing", `{"results":[]}`},
	} {
		h := newTestHarness(t)

		h.handleCounting(c.path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(c.body))
		})

		for _, headers := range []map[string]string{{"Authorization": "Macaroon root=x"}, {"Authorization": "Macaroon root=y"}, nil} {
			resp, body := h.get(t, c.target, headers)
			if resp.StatusCode != http.StatusOK || body != c.body {
				t.Errorf("%s with %v: %d %s, want the answer", c.target, headers, resp.StatusCode, body)
			}
		}

		if got := h.hitCount(c.path); got != 1 {
			t.Errorf("%s: origin hits = %d, want 1 (the user's answer cached for all)", c.target, got)
		}
	}
}

// TestCacheable_AUserAnswerShowingAPrivateSnapIsNotCached confirms the
// opposite: an answer that shows a private snap, or does not say that a
// snap is public, goes to the user who asked and is not kept.
func TestCacheable_AUserAnswerShowingAPrivateSnapIsNotCached(t *testing.T) {
	for _, c := range []struct{ path, target, body string }{
		{"/v2/snaps/info/secret", "/v2/snaps/info/secret", `{"name":"secret","snap":{"private":true}}`},
		{"/v2/snaps/info/secret", "/v2/snaps/info/secret", `{"name":"secret","snap":{}}`},
		{"/v2/snaps/info/secret", "/v2/snaps/info/secret", `{"name":"secret"}`},
		{"/v2/snaps/find", "/v2/snaps/find?q=s", `{"results":[{"name":"hello","snap":{"private":false}},{"name":"secret","snap":{"private":true}}]}`},
		{"/v2/snaps/find", "/v2/snaps/find?q=s", `{"results":[{"name":"secret","snap":{}}]}`},
		{"/v2/snaps/find", "/v2/snaps/find?q=s", `{}`},
	} {
		h := newTestHarness(t)

		h.handleCounting(c.path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(c.body))
		})

		for range 2 {
			_, _ = h.get(t, c.target, map[string]string{"Authorization": "Macaroon root=x"})
		}

		_, _ = h.get(t, c.target, nil)

		if got := h.hitCount(c.path); got != 3 {
			t.Errorf("%s answered %s: origin hits = %d, want 3 (nothing cached)", c.target, c.body, got)
		}
	}
}

// TestCacheable_NobodyJoinsAUsersFetch confirms an anonymous request does
// not wait for, and is not given, the answer to a logged-in user's
// identical request in progress, which may show the user's private snaps.
func TestCacheable_NobodyJoinsAUsersFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		release := make(chan struct{})

		h.handleCounting("/v2/snaps/info/secret", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")

			if r.Header.Get("Authorization") == "" {
				_, _ = w.Write([]byte(`{"name":"secret","snap":{"private":false}}`))

				return
			}

			<-release

			_, _ = w.Write([]byte(`{"name":"secret","snap":{"private":true}}`))
		})

		user := make(chan string, 1)

		go func() {
			_, body := h.get(t, "/v2/snaps/info/secret", map[string]string{"Authorization": "Macaroon root=x"})
			user <- body
		}()

		synctest.Wait()

		if _, body := h.get(t, "/v2/snaps/info/secret", nil); strings.Contains(body, `"private":true`) {
			t.Errorf("anonymous got the user's answer: %s", body)
		}

		close(release)

		if body := <-user; !strings.Contains(body, `"private":true`) {
			t.Errorf("user got %s, want their own answer", body)
		}
	})
}

// TestAssertion_AUsersIsFetchedAsAnyones confirms a logged-in user's
// assertion that is not cached is asked for without the user's macaroon,
// and what the store answers that way, which anyone gets, is cached.
func TestAssertion_AUsersIsFetchedAsAnyones(t *testing.T) {
	h := newTestHarness(t)

	const path = "/v2/assertions/snap-declaration/16/helloid"

	h.handleCounting(path, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("asked with the user's macaroon")
		}

		_, _ = w.Write([]byte("type: snap-declaration\n\nX"))
	})

	for _, headers := range []map[string]string{{"Authorization": "Macaroon root=x"}, nil, {"Authorization": "Macaroon root=y"}} {
		if resp, body := h.get(t, path+"?max-format=7", headers); resp.StatusCode != http.StatusOK || !strings.Contains(body, "snap-declaration") {
			t.Errorf("with %v: %d %s, want the assertion", headers, resp.StatusCode, body)
		}
	}

	if got := h.hitCount(path); got != 1 {
		t.Errorf("origin hits = %d, want 1 (cached for all)", got)
	}
}

// TestAssertion_OneOnlyTheUserGetsIsNotCached confirms the opposite: an
// assertion the store gives only to the user, as it may a private snap's,
// is fetched with the user's macaroon for that user and kept from anyone
// else.
func TestAssertion_OneOnlyTheUserGetsIsNotCached(t *testing.T) {
	h := newTestHarness(t)

	const path = "/v2/assertions/snap-declaration/16/secretid"

	h.handleCounting(path, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			http.Error(w, `{"error-list":[{"code":"not-found"}]}`, http.StatusNotFound)

			return
		}

		_, _ = w.Write([]byte("type: snap-declaration\n\nSECRET"))
	})

	user := map[string]string{"Authorization": "Macaroon root=x"}

	if resp, body := h.get(t, path+"?max-format=7", user); resp.StatusCode != http.StatusOK || !strings.Contains(body, "SECRET") {
		t.Errorf("the user: %d %s, want the assertion", resp.StatusCode, body)
	}

	if resp, body := h.get(t, path+"?max-format=7", nil); resp.StatusCode != http.StatusNotFound || strings.Contains(body, "SECRET") {
		t.Errorf("anyone after the user: %d %s, want the store's 404", resp.StatusCode, body)
	}

	if resp, _ := h.get(t, path+"?max-format=7", user); resp.StatusCode != http.StatusOK {
		t.Errorf("the user again: %d, want the assertion", resp.StatusCode)
	}

	// Each of the user's asks is one as anyone and one as the user.
	if got := h.hitCount(path); got != 5 {
		t.Errorf("origin hits = %d, want 5 (nothing cached)", got)
	}
}
