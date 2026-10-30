// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

func TestReferrersAreRelayedUncached(t *testing.T) {
	const index = `{"schemaVersion":2,"manifests":[]}`

	var calls atomic.Int32

	var gotURI atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotURI.Store(r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		w.Header().Set("OCI-Filters-Applied", "artifactType")
		_, _ = io.WriteString(w, index)
	}))
	t.Cleanup(srv.Close)

	u, _ := url.Parse(srv.URL)
	h := &Handler{Store: memstore.New(), Upstream: u}
	path := "/v2/library/x/referrers/sha256:" + testHex

	for range 2 {
		rec := get(h, http.MethodGet, path+"?artifactType=a/b&ns=docker.io")

		if rec.Code != http.StatusOK || rec.Body.String() != index {
			t.Fatalf("GET = %d %q, want 200 %q", rec.Code, rec.Body.String(), index)
		}

		if got := rec.Header().Get("OCI-Filters-Applied"); got != "artifactType" {
			t.Errorf("OCI-Filters-Applied = %q", got)
		}
	}

	if calls.Load() != 2 {
		t.Errorf("upstream calls = %d, want 2 (not cached)", calls.Load())
	}

	if want := path + "?artifactType=a%2Fb"; gotURI.Load() != want {
		t.Errorf("upstream URI = %v, want %v", gotURI.Load(), want)
	}
}

func TestReferrersUpstream404IsRelayed(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)

	u, _ := url.Parse(srv.URL)
	h := &Handler{Store: memstore.New(), Upstream: u}

	if rec := get(h, http.MethodGet, "/v2/library/x/referrers/sha256:"+testHex); rec.Code != http.StatusNotFound {
		t.Errorf("GET = %d, want 404", rec.Code)
	}
}
