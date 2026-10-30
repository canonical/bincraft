// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"net/http"
	"testing"
)

func compress(t *testing.T, encoding string, data []byte) []byte {
	t.Helper()

	var buf bytes.Buffer

	var w interface {
		Write([]byte) (int, error)
		Close() error
	}

	switch encoding {
	case "gzip":
		w = gzip.NewWriter(&buf)
	case "deflate":
		w = zlib.NewWriter(&buf)
	case "raw-deflate":
		fw, err := flate.NewWriter(&buf, flate.DefaultCompression)
		if err != nil {
			t.Fatal(err)
		}

		w = fw
	default:
		t.Fatalf("unknown encoding %q", encoding)
	}

	_, _ = w.Write(data)
	_ = w.Close()

	return buf.Bytes()
}

func TestDecodeBody(t *testing.T) {
	plain := []byte(`{"hello":"world"}`)

	for _, tc := range []struct {
		name, header string
		body         func() []byte
	}{
		{"identity", "identity", func() []byte { return plain }},
		{"empty", "", func() []byte { return plain }},
		{"gzip", "gzip", func() []byte { return compress(t, "gzip", plain) }},
		{"x-gzip", "X-Gzip", func() []byte { return compress(t, "gzip", plain) }},
		{"deflate", "deflate", func() []byte { return compress(t, "deflate", plain) }},
		{"raw deflate", "deflate", func() []byte { return compress(t, "raw-deflate", plain) }},
		{"stacked", "deflate, gzip", func() []byte { return compress(t, "gzip", compress(t, "deflate", plain)) }},
	} {
		got, err := decodeBody(tc.body(), tc.header)
		if err != nil || !bytes.Equal(got, plain) {
			t.Errorf("%s: decodeBody = %q, %v, want %q", tc.name, got, err, plain)
		}
	}

	if _, err := decodeBody(plain, "br"); !errors.Is(err, errUnsupportedEncoding) {
		t.Errorf("br: err = %v, want errUnsupportedEncoding", err)
	}

	if _, err := decodeBody([]byte("not gzip"), "gzip"); err == nil {
		t.Error("corrupt gzip body decoded without an error")
	}
}

// compressedStore registers a /v2/snaps/info/hello handler that answers
// with encoding whatever the request asked for, as a store has been seen
// to, and returns the number of origin hits.
func (h *testHarness) compressedStore(t *testing.T, encoding, body string) {
	t.Helper()

	h.handleCounting("/v2/snaps/info/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch encoding {
		case "br":
			w.Header().Set("Content-Encoding", "br")
			_, _ = w.Write([]byte("\x0b\x00\x80opaque"))
		default:
			w.Header().Set("Content-Encoding", map[string]string{"gzip": "gzip", "deflate": "deflate"}[encoding])
			_, _ = w.Write(compress(t, encoding, []byte(body)))
		}
	})
}

func TestRelay_UnrequestedCompressionIsDecodedRewrittenAndCachedInTheClear(t *testing.T) {
	const body = `{"name":"hello","channel-map":[{"download":{"url":"https://cdn.example/x","sha3-384":"abcd","size":1}}]}`

	for _, encoding := range []string{"gzip", "deflate"} {
		t.Run(encoding, func(t *testing.T) {
			h := newTestHarness(t)
			h.compressedStore(t, encoding, body)

			for i := range 2 {
				resp := h.do(t, http.MethodGet, "/v2/snaps/info/hello", nil, map[string]string{"Accept-Encoding": "identity"})
				got := mustReadAll(t, resp.Body)
				_ = resp.Body.Close()

				if enc := resp.Header.Get("Content-Encoding"); enc != "" {
					t.Errorf("request %d: Content-Encoding = %q, want none: the body is served decoded", i, enc)
				}

				if want := h.snapSrv.URL + "/v2/download/sha3-384/abcd"; !bytes.Contains(got, []byte(want)) {
					t.Fatalf("request %d: body = %q, want the URL rewritten to %s", i, got, want)
				}
			}

			if hits := h.hitCount("/v2/snaps/info/hello"); hits != 1 {
				t.Errorf("origin hits = %d, want 1 (the second answer comes from the cache)", hits)
			}
		})
	}
}

func TestRelay_UndecodableEncodingIsRelayedAsIsAndNotCached(t *testing.T) {
	h := newTestHarness(t)
	h.compressedStore(t, "br", "")

	for range 2 {
		resp := h.do(t, http.MethodGet, "/v2/snaps/info/hello", nil, map[string]string{"Accept-Encoding": "identity"})
		got := mustReadAll(t, resp.Body)
		_ = resp.Body.Close()

		if resp.Header.Get("Content-Encoding") != "br" || string(got) != "\x0b\x00\x80opaque" {
			t.Fatalf("response = %q (Content-Encoding %q), want the original bytes and encoding", got, resp.Header.Get("Content-Encoding"))
		}
	}

	if hits := h.hitCount("/v2/snaps/info/hello"); hits != 2 {
		t.Errorf("origin hits = %d, want 2: an encoded body must not be cached", hits)
	}
}
