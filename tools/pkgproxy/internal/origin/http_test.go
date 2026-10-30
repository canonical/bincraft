// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package origin

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// fixture serves testdata/apt/debian/release-bookworm.txt, a trimmed but
// real Debian Release file, the way a real archive HTTP server would:
// conditional GET via If-Modified-Since, and byte-range support.
func fixtureServer(t *testing.T) (*httptest.Server, time.Time) {
	t.Helper()

	body, err := os.ReadFile("../../testdata/apt/debian/release-bookworm.txt")
	if err != nil {
		t.Fatal(err)
	}
	// Real archives serve Last-Modified derived from the file's publish
	// time; round to whole seconds since that's all HTTP dates carry.
	lastMod := time.Now().Add(-24 * time.Hour).Truncate(time.Second)

	mux := http.NewServeMux()
	mux.HandleFunc("/debian/dists/bookworm/Release", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		http.ServeContent(w, r, "Release", lastMod, bytes.NewReader(body))
	})
	mux.HandleFunc("/notfound", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv, lastMod
}

func TestHTTPFetcher_FullFetch(t *testing.T) {
	srv, lastMod := fixtureServer(t)
	f := NewHTTPFetcher(srv.Client())

	resp, err := f.Fetch(t.Context(), srv.URL+"/debian/dists/bookworm/Release", ConditionalHeaders{})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	want, _ := os.ReadFile("../../testdata/apt/debian/release-bookworm.txt")
	if string(body) != string(want) {
		t.Errorf("body mismatch: got %d bytes, want %d bytes", len(body), len(want))
	}

	if !resp.LastModified.Equal(lastMod) {
		t.Errorf("LastModified = %v, want %v", resp.LastModified, lastMod)
	}

	if !resp.AcceptRanges {
		t.Errorf("AcceptRanges = false, want true")
	}
}

func TestHTTPFetcher_ConditionalNotModified(t *testing.T) {
	srv, lastMod := fixtureServer(t)
	f := NewHTTPFetcher(srv.Client())

	resp, err := f.Fetch(t.Context(), srv.URL+"/debian/dists/bookworm/Release", ConditionalHeaders{
		IfModifiedSince: lastMod,
	})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("StatusCode = %d, want 304", resp.StatusCode)
	}
}

func TestHTTPFetcher_ConditionalModifiedSince(t *testing.T) {
	srv, lastMod := fixtureServer(t)
	f := NewHTTPFetcher(srv.Client())

	resp, err := f.Fetch(t.Context(), srv.URL+"/debian/dists/bookworm/Release", ConditionalHeaders{
		IfModifiedSince: lastMod.Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200 (client's copy predates origin's)", resp.StatusCode)
	}
}

func TestHTTPFetcher_Range(t *testing.T) {
	srv, _ := fixtureServer(t)
	f := NewHTTPFetcher(srv.Client())

	resp, err := f.Fetch(t.Context(), srv.URL+"/debian/dists/bookworm/Release", ConditionalHeaders{
		Range: &ByteRange{Start: 0, End: 9},
	})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("StatusCode = %d, want 206", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	if len(body) != 10 {
		t.Fatalf("got %d bytes, want 10", len(body))
	}

	want, _ := os.ReadFile("../../testdata/apt/debian/release-bookworm.txt")
	if string(body) != string(want[:10]) {
		t.Errorf("body = %q, want %q", body, want[:10])
	}
}

func TestHTTPFetcher_NotFound(t *testing.T) {
	srv, _ := fixtureServer(t)
	f := NewHTTPFetcher(srv.Client())

	resp, err := f.Fetch(t.Context(), srv.URL+"/notfound", ConditionalHeaders{})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", resp.StatusCode)
	}
}
