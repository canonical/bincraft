// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

// findBody is in the order the proxy writes JSON in (sorted keys), as it
// parses and rewrites every JSON answer.
const findBody = `{"results":[{"name":"hello","revision":{"download":{"size":1},"revision":42,"version":"2.10"},"snap":{"title":"hello"},"snap-id":"helloid"}]}`

// findPath is a find request as snapd makes it for "snap find hello".
const findPath = "/v2/snaps/find?q=hello&fields=title,version,download&architecture=amd64&confinement=strict,classic"

func newFindHarness(t *testing.T) (*testHarness, *fakeClock) {
	t.Helper()

	h, clock := newClockedHarness(t)

	h.handleCounting("/v2/snaps/find", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=300")
		_, _ = io.WriteString(w, findBody)
	})

	return h, clock
}

func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()

	u, err := url.Parse("/v2/snaps/find?" + raw)
	if err != nil {
		t.Fatal(err)
	}

	return u.Query()
}

func TestFindKey_SpellingsOfTheSameQueryAreOneKey(t *testing.T) {
	base := findKey(mustQuery(t, "q=text+editor&fields=title,version&architecture=amd64"), http.Header{})

	for name, raw := range map[string]string{
		"case":                    "q=TEXT+Editor&fields=title,version&architecture=amd64",
		"whitespace":              "q=++text+++editor+&fields=title,version&architecture=amd64",
		"order of the fields":     "q=text+editor&fields=version,title&architecture=amd64",
		"fields repeated":         "q=text+editor&fields=title&fields=version&architecture=amd64",
		"a field named twice":     "q=text+editor&fields=title,version,title&architecture=amd64",
		"empty field":             "q=text+editor&fields=title,,version&architecture=amd64",
		"field with spaces":       "q=text+editor&fields=+title+,+version&architecture=amd64",
		"order of the parameters": "architecture=amd64&fields=title,version&q=text+editor",
	} {
		if got := findKey(mustQuery(t, raw), http.Header{}); got != base {
			t.Errorf("%s: key %q differs from %q", name, got, base)
		}
	}
}

func TestFindKey_NormalisationIsASCIIOnly(t *testing.T) {
	a := findKey(mustQuery(t, "q=%C3%89diteur"), http.Header{})
	b := findKey(mustQuery(t, "q=%C3%A9diteur"), http.Header{})
	c := findKey(mustQuery(t, "q=text%C2%A0editor"), http.Header{})
	d := findKey(mustQuery(t, "q=text+editor"), http.Header{})

	if a == b {
		t.Error("non-ASCII case was folded, which the store was not seen to do")
	}

	if c == d {
		t.Error("a no-break space was collapsed like a space")
	}

	if findKey(mustQuery(t, "q=%09text%0A+EDITOR"), http.Header{}) != d {
		t.Error("ASCII tab and newline were not collapsed")
	}
}

func TestFindKey_WhatSelectsADifferentAnswerSelectsADifferentKey(t *testing.T) {
	const query = "q=editor&fields=title&architecture=amd64&confinement=strict"

	base := findKey(mustQuery(t, query), http.Header{})

	for name, k := range map[string]string{
		"another term":                findKey(mustQuery(t, "q=editors&fields=title&architecture=amd64&confinement=strict"), http.Header{}),
		"a name, not a term":          findKey(mustQuery(t, "name=editor&fields=title&architecture=amd64&confinement=strict"), http.Header{}),
		"another field":               findKey(mustQuery(t, "q=editor&fields=title,summary&architecture=amd64&confinement=strict"), http.Header{}),
		"another architecture":        findKey(mustQuery(t, "q=editor&fields=title&architecture=arm64&confinement=strict"), http.Header{}),
		"another confinement":         findKey(mustQuery(t, "q=editor&fields=title&architecture=amd64&confinement=strict,classic"), http.Header{}),
		"a category":                  findKey(mustQuery(t, query+"&category=featured"), http.Header{}),
		"a channel":                   findKey(mustQuery(t, query+"&channel=stable"), http.Header{}),
		"another series":              findKey(mustQuery(t, query), http.Header{"Snap-Device-Series": {"18"}}),
		"another store":               findKey(mustQuery(t, query), http.Header{"Snap-Device-Store": {"brand"}}),
		"another architecture header": findKey(mustQuery(t, query), http.Header{"Snap-Device-Architecture": {"arm64"}}),
		"classic":                     findKey(mustQuery(t, query), http.Header{"Snap-Classic": {"true"}}),
		"capabilities":                findKey(mustQuery(t, query), http.Header{"Snap-Device-Capabilities": {"default-tracks"}}),
	} {
		if k == base {
			t.Errorf("%s: the key is the same as the base one", name)
		}
	}

	if !strings.HasPrefix(base, "find/") {
		t.Errorf("key = %q, want the find/ prefix", base)
	}
}

func TestFind_IsCachedForWhatTheStoreAnnouncesAndSpellingsShareTheEntry(t *testing.T) {
	h, clock := newFindHarness(t)

	for _, path := range []string{findPath, findPath, strings.Replace(findPath, "q=hello", "q=%20HELLO%20", 1)} {
		resp, body := h.get(t, path, nil)
		if resp.StatusCode != http.StatusOK || body != findBody {
			t.Fatalf("%s: %d %q", path, resp.StatusCode, body)
		}
	}

	if got := h.hitCount("/v2/snaps/find"); got != 1 {
		t.Fatalf("store requests for three identical searches = %d, want 1", got)
	}

	clock.Advance(299 * time.Second)
	h.get(t, findPath, nil)

	if got := h.hitCount("/v2/snaps/find"); got != 1 {
		t.Errorf("store requests inside max-age = %d, want 1", got)
	}

	clock.Advance(2 * time.Second)
	h.get(t, findPath, nil)

	if got := h.hitCount("/v2/snaps/find"); got != 2 {
		t.Errorf("store requests past max-age = %d, want 2", got)
	}
}

func TestFind_DifferentSearchesAreDifferentFetches(t *testing.T) {
	h, _ := newFindHarness(t)

	h.get(t, findPath, nil)
	h.get(t, strings.Replace(findPath, "q=hello", "q=other", 1), nil)
	h.get(t, findPath, map[string]string{"Snap-Device-Architecture": "arm64"})

	if got := h.hitCount("/v2/snaps/find"); got != 3 {
		t.Errorf("store requests = %d, want 3", got)
	}
}

func TestFind_AnExpiredAnswerIsServedWhenTheStoreCannotAnswer(t *testing.T) {
	for name, status := range map[string]int{"429": http.StatusTooManyRequests, "503": http.StatusServiceUnavailable} {
		t.Run(name, func(t *testing.T) {
			h, clock := newClockedHarness(t)

			var down atomic.Bool

			h.handleCounting("/v2/snaps/find", func(w http.ResponseWriter, r *http.Request) {
				if down.Load() {
					w.WriteHeader(status)

					return
				}

				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "public, max-age=300")
				_, _ = io.WriteString(w, findBody)
			})

			h.get(t, findPath, nil)
			clock.Advance(time.Hour)
			down.Store(true)

			if resp, body := h.get(t, findPath, nil); resp.StatusCode != http.StatusOK || body != findBody {
				t.Errorf("while the store fails: %d %q, want the expired answer", resp.StatusCode, body)
			}

			// A search the store was never asked cannot be answered.
			if resp, _ := h.get(t, strings.Replace(findPath, "q=hello", "q=unseen", 1), nil); resp.StatusCode != status {
				t.Errorf("an unseen search while the store fails: %d, want the store's %d relayed", resp.StatusCode, status)
			}
		})
	}
}

func TestFind_AnErrorIsNotCached(t *testing.T) {
	h, _ := newClockedHarness(t)

	var bad atomic.Bool

	bad.Store(true)

	h.handleCounting("/v2/snaps/find", func(w http.ResponseWriter, r *http.Request) {
		if bad.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error-list":[{"code":"bad-query","message":"Bad parameters"}]}`)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, findBody)
	})

	if resp, body := h.get(t, "/v2/snaps/find?name=he", nil); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Bad parameters") {
		t.Errorf("= %d %q, want the store's 400 relayed", resp.StatusCode, body)
	}

	bad.Store(false)

	if resp, _ := h.get(t, "/v2/snaps/find?name=he", nil); resp.StatusCode != http.StatusOK {
		t.Errorf("after the store recovered: %d, want 200 (the 400 was cached)", resp.StatusCode)
	}
}

func TestFind_WhoAsksDecidesWhetherItIsCached(t *testing.T) {
	for name, tc := range map[string]struct {
		headers map[string]string
		query   string
		cached  bool
	}{
		"nobody":                       {nil, "", true},
		"a device on the public store": {map[string]string{"Snap-Device-Authorization": "Macaroon root=x"}, "", true},
		"a user":                       {map[string]string{"Authorization": "Macaroon root=x"}, "", false},
		"a device on a brand store":    {map[string]string{"Snap-Device-Authorization": "Macaroon root=x", "Snap-Device-Store": "brand"}, "", false},
		"a search of private snaps":    {nil, "&private=true", false},
		"private spelled as false":     {nil, "&private=false", true},
		"private as a value not known": {nil, "&private=maybe", false},
	} {
		h, _ := newFindHarness(t)

		for range 3 {
			h.get(t, findPath+tc.query, tc.headers)
		}

		want := int64(3)
		if tc.cached {
			want = 1
		}

		if got := h.hitCount("/v2/snaps/find"); got != want {
			t.Errorf("%s: store requests = %d, want %d", name, got, want)
		}
	}
}

func TestFind_OfflineServesWhatWasSearchedAndRefusesWhatWasNot(t *testing.T) {
	h, clock := newFindHarness(t)

	sw := new(offline.Switch)
	h.handler.Offline = sw
	h.handler.Transport = sw.Transport(h.handler.Transport)

	h.get(t, findPath, nil)
	clock.Advance(24 * time.Hour)
	sw.SetMode(offline.ModeOffline)

	before := h.hitCount("/v2/snaps/find")

	if resp, body := h.get(t, findPath, nil); resp.StatusCode != http.StatusOK || body != findBody {
		t.Errorf("a search made before: %d %q, want it served however old", resp.StatusCode, body)
	}

	if resp, _ := h.get(t, strings.Replace(findPath, "q=hello", "q=unseen", 1), nil); resp.StatusCode != http.StatusBadGateway {
		t.Errorf("a search never made: %d, want the 502 the middleware turns into an answer", resp.StatusCode)
	}

	if got := h.hitCount("/v2/snaps/find") - before; got != 0 {
		t.Errorf("store requests while offline = %d, want 0", got)
	}
}
