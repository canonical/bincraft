// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	tagPath       = "/v2/library/x/manifests/latest"
	otherManifest = `{"schemaVersion":2,"config":{"size":1}}`
	testTTL       = time.Minute
	pastTTL       = 2 * time.Minute
	withinTTL     = 30 * time.Second
)

// tagFixture is a handler with a controllable clock in front of a
// manifestRegistry.
type tagFixture struct {
	reg *manifestRegistry
	h   *Handler
	now time.Time
}

func newTagFixture(t *testing.T) *tagFixture {
	t.Helper()

	reg := newManifestRegistry(t, testManifest)
	f := &tagFixture{reg: reg, h: reg.handler(t), now: time.Now()}
	f.h.RevalidateTTL = testTTL
	f.h.Now = func() time.Time { return f.now }

	return f
}

func (f *tagFixture) counts() (gets, heads int32) {
	return f.reg.gets.Load(), f.reg.heads.Load()
}

func TestTagFirstFetchThenServedFromCacheWithinTTL(t *testing.T) {
	f := newTagFixture(t)

	for i := range 3 {
		rec := get(f.h, http.MethodGet, tagPath)
		if rec.Code != http.StatusOK || rec.Body.String() != testManifest {
			t.Fatalf("request %d = %d %q", i, rec.Code, rec.Body.String())
		}

		if got := rec.Header().Get("Docker-Content-Digest"); got != digestOf(testManifest) {
			t.Errorf("request %d digest = %q", i, got)
		}

		f.now = f.now.Add(withinTTL / 4)
	}

	// The first request asks with a HEAD, then fetches the digest it
	// names; the others need no upstream traffic at all.
	if gets, heads := f.counts(); gets != 1 || heads != 1 {
		t.Errorf("gets=%d heads=%d, want 1 and 1", gets, heads)
	}
}

func TestTagRevalidatedWithHeadAndUnchangedIsNotRefetched(t *testing.T) {
	f := newTagFixture(t)
	get(f.h, http.MethodGet, tagPath)

	f.now = f.now.Add(pastTTL)

	if rec := get(f.h, http.MethodGet, tagPath); rec.Body.String() != testManifest {
		t.Fatalf("body = %q", rec.Body.String())
	}

	if gets, heads := f.counts(); gets != 1 || heads != 2 {
		t.Errorf("gets=%d heads=%d, want 1 and 2", gets, heads)
	}

	// The pointer was refreshed, so the next request needs no upstream
	// traffic at all.
	get(f.h, http.MethodGet, tagPath)

	if gets, heads := f.counts(); gets != 1 || heads != 2 {
		t.Errorf("after refresh gets=%d heads=%d, want 1 and 2", gets, heads)
	}
}

func TestTagMovedToNewDigest(t *testing.T) {
	f := newTagFixture(t)
	get(f.h, http.MethodGet, tagPath)

	f.reg.body.Store(otherManifest)
	f.now = f.now.Add(pastTTL)

	rec := get(f.h, http.MethodGet, tagPath)
	if rec.Body.String() != otherManifest || rec.Header().Get("Docker-Content-Digest") != digestOf(otherManifest) {
		t.Fatalf("got %q (%s), want the moved tag's new manifest", rec.Body.String(), rec.Header().Get("Docker-Content-Digest"))
	}

	// The old manifest is still reachable by its digest, from cache.
	before := f.reg.calls.Load()

	if rec := get(f.h, http.MethodGet, "/v2/library/x/manifests/"+digestOf(testManifest)); rec.Body.String() != testManifest {
		t.Errorf("old digest body = %q", rec.Body.String())
	}

	if f.reg.calls.Load() != before {
		t.Error("old digest was not served from cache")
	}
}

func TestTagStaleServedWhenUpstreamFails(t *testing.T) {
	f := newTagFixture(t)
	get(f.h, http.MethodGet, tagPath)

	f.reg.status.Store(http.StatusServiceUnavailable)
	f.now = f.now.Add(pastTTL)

	rec := get(f.h, http.MethodGet, tagPath)
	if rec.Code != http.StatusOK || rec.Body.String() != testManifest {
		t.Errorf("got %d %q, want the stale manifest", rec.Code, rec.Body.String())
	}
}

func TestTagStaleServedWhenUpstreamDenies(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		f := newTagFixture(t)
		get(f.h, http.MethodGet, tagPath)

		f.reg.status.Store(int32(status))
		f.now = f.now.Add(pastTTL)

		if rec := get(f.h, http.MethodGet, tagPath); rec.Code != http.StatusOK || rec.Body.String() != testManifest {
			t.Errorf("after %d: got %d %q, want the stale manifest", status, rec.Code, rec.Body.String())
		}
	}
}

func TestTagDeniedWithNothingCachedIs404(t *testing.T) {
	f := newTagFixture(t)
	f.reg.status.Store(http.StatusUnauthorized)

	if rec := get(f.h, http.MethodGet, tagPath); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestTagMissResolvesCachedDigestWithoutGet(t *testing.T) {
	f := newTagFixture(t)
	get(f.h, http.MethodGet, "/v2/library/x/manifests/"+digestOf(testManifest))

	if rec := get(f.h, http.MethodGet, tagPath); rec.Code != http.StatusOK || rec.Body.String() != testManifest {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}

	if gets, heads := f.counts(); gets != 1 || heads != 1 {
		t.Errorf("gets=%d heads=%d, want 1 (the digest pull) and 1", gets, heads)
	}
}

func TestTagMovedToCachedDigestIsNotRefetched(t *testing.T) {
	f := newTagFixture(t)
	get(f.h, http.MethodGet, tagPath)

	f.reg.body.Store(otherManifest)
	get(f.h, http.MethodGet, "/v2/library/x/manifests/"+digestOf(otherManifest))

	gets, _ := f.counts()
	f.now = f.now.Add(pastTTL)

	if rec := get(f.h, http.MethodGet, tagPath); rec.Body.String() != otherManifest {
		t.Fatalf("got %q, want the moved tag's new manifest", rec.Body.String())
	}

	if after, _ := f.counts(); after != gets {
		t.Errorf("gets %d -> %d, want the cached digest served", gets, after)
	}
}

func TestTagHeadWithoutDigestFallsBackToGet(t *testing.T) {
	f := newTagFixture(t)
	f.reg.headNoDigest.Store(true)

	rec := get(f.h, http.MethodGet, tagPath)
	if rec.Code != http.StatusOK || rec.Body.String() != testManifest {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}

	if gets, heads := f.counts(); gets != 1 || heads != 1 {
		t.Errorf("gets=%d heads=%d, want 1 and 1", gets, heads)
	}
}

func TestTagGoneUpstreamIs404(t *testing.T) {
	f := newTagFixture(t)
	get(f.h, http.MethodGet, tagPath)

	f.reg.status.Store(http.StatusNotFound)
	f.now = f.now.Add(pastTTL)

	if rec := get(f.h, http.MethodGet, tagPath); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestTagUnknownIs404(t *testing.T) {
	f := newTagFixture(t)

	if rec := get(f.h, http.MethodGet, "/v2/library/x/manifests/nosuchtag"); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestTagHeadHasDigestButNoBody(t *testing.T) {
	f := newTagFixture(t)

	rec := get(f.h, http.MethodHead, tagPath)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Docker-Content-Digest") != digestOf(testManifest) {
		t.Errorf("HEAD = %d, %d body bytes, digest %q", rec.Code, rec.Body.Len(), rec.Header().Get("Docker-Content-Digest"))
	}
}

func TestTagPointerIsPerAcceptHeader(t *testing.T) {
	f := newTagFixture(t)

	accepts := []string{ociManifestType, "application/vnd.docker.distribution.manifest.v2+json"}

	for round := range 2 {
		for _, accept := range accepts {
			req, _ := http.NewRequest(http.MethodGet, tagPath, nil)
			req.Header.Set("Accept", accept)

			rec := httptest.NewRecorder()
			f.h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("Accept %q = %d", accept, rec.Code)
			}

			if got := f.reg.lastAccept.Load(); round == 0 && got != accept {
				t.Errorf("upstream saw Accept %q, want %q", got, accept)
			}
		}
	}

	// Each Accept is resolved by its own HEAD, once; the registry answers
	// both with the same manifest, which is fetched once.
	if gets, heads := f.counts(); gets != 1 || heads != int32(len(accepts)) {
		t.Errorf("gets=%d heads=%d, want 1 and one per distinct Accept", gets, heads)
	}
}

func TestTagPointerIsSharedByEverySpellingOfAnAcceptSet(t *testing.T) {
	f := newTagFixture(t)

	const index = "application/vnd.oci.image.index.v1+json"

	for _, accept := range [][]string{
		{ociManifestType, index},
		{index + ", " + ociManifestType},
		{ociManifestType + ";q=0.9," + index + "," + ociManifestType},
		{strings.ToUpper(index), " " + ociManifestType + " "},
	} {
		req, _ := http.NewRequest(http.MethodGet, tagPath, nil)
		req.Header[http.CanonicalHeaderKey("Accept")] = accept

		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("Accept %q = %d", accept, rec.Code)
		}
	}

	if gets, _ := f.counts(); gets != 1 {
		t.Errorf("gets = %d, want 1 for one set of media types", gets)
	}
}

func TestAcceptedTypes(t *testing.T) {
	for _, c := range []struct {
		accept []string
		want   []string
	}{
		{nil, nil},
		{[]string{""}, nil},
		{[]string{"b, a", "a"}, []string{"a", "b"}},
		{[]string{"a;q=0.5", "b ; q=0", "c;q=0.0"}, []string{"a"}},
		{[]string{"A/B; charset=x"}, []string{"a/b"}},
	} {
		if got := acceptedTypes(c.accept); !slices.Equal(got, c.want) {
			t.Errorf("acceptedTypes(%q) = %q, want %q", c.accept, got, c.want)
		}
	}
}

func TestTagKeysDoNotCollide(t *testing.T) {
	seen := map[string]string{}

	for _, c := range [][2]string{{"a/b", "c"}, {"a/b/c", "x"}, {"a", "b"}, {"a/b", "d"}} {
		k := tagKey(c[0], c[1], nil)
		if prev, dup := seen[k]; dup {
			t.Errorf("%v and %s share key %q", c, prev, k)
		}

		seen[k] = c[0] + ":" + c[1]
	}
}
