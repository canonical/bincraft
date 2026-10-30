// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

const halJSON = "application/hal+json"

func TestRewriteV1_PackageURLsAndLinks(t *testing.T) {
	body := `{"_links":{"self":{"href":"https://search.apps.ubuntu.com/api/v1/search?q=a"},"next":{"href":"https://search.apps.ubuntu.com/api/v1/search?q=a&page=2"}},` +
		`"_embedded":{"clickindex:package":[` +
		`{"package_name":"hello","revision":7,"download_sha3_384":"abcd","binary_filesize":42,` +
		`"download_url":"https://api.snapcraft.io/api/v1/snaps/download/hello_7.snap",` +
		`"anon_download_url":"https://api.snapcraft.io/api/v1/snaps/download/anon/hello_7.snap",` +
		`"icon_url":"https://dashboard.snapcraft.io/icon.png"},` +
		`{"package_name":"nohash","download_url":"https://cdn.example/x.snap"}]}}`

	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}

	type seen struct {
		hash, origin, name string
		size               int64
		revision           int
	}

	var got []seen

	out := rewriteV1(v, "http://pkgproxy:3142", func(hash string, size int64, origin, name string, revision int) {
		got = append(got, seen{hash, origin, name, size, revision})
	})

	want := seen{"abcd", "https://api.snapcraft.io/api/v1/snaps/download/anon/hello_7.snap", "hello", 42, 7}
	if len(got) != 1 || got[0] != want {
		t.Errorf("remembered %+v, want [%+v]", got, want)
	}

	root := out.(map[string]any)
	pkgs := root["_embedded"].(map[string]any)["clickindex:package"].([]any)
	hello, nohash := pkgs[0].(map[string]any), pkgs[1].(map[string]any)
	local := "http://pkgproxy:3142/v2/download/sha3-384/abcd"

	for _, k := range []string{"download_url", "anon_download_url"} {
		if hello[k] != local {
			t.Errorf("%s = %v, want %s", k, hello[k], local)
		}
	}

	if hello["icon_url"] != "https://dashboard.snapcraft.io/icon.png" {
		t.Errorf("icon_url = %v, want it untouched", hello["icon_url"])
	}

	if nohash["download_url"] != "https://cdn.example/x.snap" {
		t.Errorf("download_url without a hash = %v, want it untouched", nohash["download_url"])
	}

	next := root["_links"].(map[string]any)["next"].(map[string]any)["href"]
	if next != "http://pkgproxy:3142/api/v1/search?q=a&page=2" {
		t.Errorf("next href = %v, want it re-based", next)
	}
}

func TestCatalog_CachedPerQueryAndHeaders(t *testing.T) {
	h := newTestHarness(t)

	h.handleCounting("/api/v1/snaps/sections", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", halJSON)
		_, _ = io.WriteString(w, `{"_embedded":{"clickindex:sections":[]}}`)
	})

	get := func(query string, headers map[string]string) *http.Response {
		resp := h.do(t, http.MethodGet, "/api/v1/snaps/sections"+query, nil, headers)
		_ = resp.Body.Close()

		return resp
	}

	get("", nil)

	if resp := get("", nil); resp.Header.Get("Content-Type") != halJSON {
		t.Errorf("cached Content-Type = %q, want %q", resp.Header.Get("Content-Type"), halJSON)
	}

	if got := h.hitCount("/api/v1/snaps/sections"); got != 1 {
		t.Fatalf("origin hits after two identical requests = %d, want 1", got)
	}

	get("?x=1", nil)
	get("", map[string]string{"X-Ubuntu-Architecture": "arm64"})

	if got := h.hitCount("/api/v1/snaps/sections"); got != 3 {
		t.Errorf("origin hits with another query and architecture = %d, want 3", got)
	}

	get("", map[string]string{"Authorization": "Macaroon root=x"})
	get("", map[string]string{"Authorization": "Macaroon root=x"})

	if got := h.hitCount("/api/v1/snaps/sections"); got != 5 {
		t.Errorf("origin hits with credentials = %d, want 5 (never cached)", got)
	}
}

func TestV1Details_DownloadIsCachedThroughRedirect(t *testing.T) {
	h := newTestHarness(t)
	blob := []byte("v1 snap content")
	hash := sha384Hex(blob)

	h.handleCounting("/api/v1/snaps/details/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", halJSON)
		_, _ = io.WriteString(w, `{"package_name":"hello","revision":3,"download_sha3_384":"`+hash+`","binary_filesize":15,`+
			`"anon_download_url":"`+h.storeSrv.URL+`/api/v1/snaps/download/hello_3.snap"}`)
	})
	h.handleCounting("/api/v1/snaps/download/hello_3.snap", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/cdn/hello_3.snap", http.StatusFound)
	})
	h.handleCounting("/cdn/hello_3.snap", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(blob)
	})

	resp := h.do(t, http.MethodGet, "/api/v1/snaps/details/hello", nil, nil)

	var details map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&details); err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	u, err := url.Parse(details["anon_download_url"].(string))
	if err != nil || !strings.HasSuffix(u.Path, "/v2/download/sha3-384/"+hash) {
		t.Fatalf("anon_download_url = %v, want the blob URL", details["anon_download_url"])
	}

	for range 2 {
		resp = h.do(t, http.MethodGet, u.Path, nil, nil)
		got := mustReadAll(t, resp.Body)
		_ = resp.Body.Close()

		if string(got) != string(blob) {
			t.Fatalf("blob = %q, want %q", got, blob)
		}
	}

	if got := h.hitCount("/cdn/hello_3.snap"); got != 1 {
		t.Errorf("CDN hits after two downloads = %d, want 1 (cached)", got)
	}
}

func TestServeRedirected_FollowsTheRedirectAndResumes(t *testing.T) {
	h := newTestHarness(t)
	blob := "0123456789"

	h.handleCounting("/api/v1/snaps/download/hello_3.snap", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/cdn/hello_3.snap", http.StatusFound)
	})
	h.handleCounting("/cdn/hello_3.snap", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(blob))
	})

	resp := h.do(t, http.MethodGet, "/api/v1/snaps/download/hello_3.snap", nil, nil)
	got := mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK || string(got) != blob || resp.Header.Get("Location") != "" {
		t.Errorf("GET = %d %q (Location %q), want 200 %q with no redirect", resp.StatusCode, got, resp.Header.Get("Location"), blob)
	}

	resp = h.do(t, http.MethodGet, "/api/v1/snaps/download/hello_3.snap", nil, map[string]string{"Range": "bytes=4-6"})
	got = mustReadAll(t, resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusPartialContent || string(got) != "456" || resp.Header.Get("Content-Range") != "bytes 4-6/10" {
		t.Errorf("Range GET = %d %q (%q), want 206 %q bytes 4-6/10", resp.StatusCode, got, resp.Header.Get("Content-Range"), "456")
	}
}

func TestDropCredentialsOnForeignRedirect(t *testing.T) {
	via := []*http.Request{{URL: &url.URL{Host: "api.snapcraft.io"}}}

	for host, wantKept := range map[string]bool{"api.snapcraft.io": true, "cdn.example": false} {
		req := &http.Request{URL: &url.URL{Host: host}, Header: http.Header{}}
		req.Header.Set("Authorization", "a")
		req.Header.Set("Snap-Device-Authorization", "d")

		if err := dropCredentialsOnForeignRedirect(req, via); err != nil {
			t.Fatal(err)
		}

		if kept := req.Header.Get("Snap-Device-Authorization") != "" && req.Header.Get("Authorization") != ""; kept != wantKept {
			t.Errorf("redirect to %s: credentials kept = %v, want %v", host, kept, wantKept)
		}
	}
}

func TestDeviceSessionCallsAreRelayedNeverCached(t *testing.T) {
	h := newTestHarness(t)

	h.handleCounting("/api/v1/snaps/auth/nonces", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"nonce":"n","echo":"`+string(body)+`","dev":"`+r.Header.Get("X-Device-Authorization")+`"}`)
	})

	for range 2 {
		resp := h.do(t, http.MethodPost, "/api/v1/snaps/auth/nonces", []byte("x"), map[string]string{"X-Device-Authorization": "dev"})
		got := mustReadAll(t, resp.Body)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK || !jsonEqual(t, got, []byte(`{"nonce":"n","echo":"x","dev":"dev"}`)) {
			t.Fatalf("POST = %d %s, want the body and header relayed", resp.StatusCode, got)
		}
	}

	if got := h.hitCount("/api/v1/snaps/auth/nonces"); got != 2 {
		t.Errorf("origin hits = %d, want 2 (a nonce is single-use)", got)
	}
}
