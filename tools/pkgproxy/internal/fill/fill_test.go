// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package fill

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/store"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// TestDrain: a fill that is being discarded waits for the requests that
// joined it, but never longer than the given timeout.
func TestDrain(t *testing.T) {
	t.Run("returns once the last reader leaves", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFill(nil, "")
			f.join()

			done := make(chan struct{})

			go func() {
				f.drain(time.Hour)
				close(done)
			}()

			synctest.Wait()

			select {
			case <-done:
				t.Fatal("drain returned while a reader was still there")
			default:
			}

			start := time.Now()

			f.leave()
			<-done

			if d := time.Since(start); d != 0 {
				t.Errorf("drain returned %v after the last reader left, want at once", d)
			}
		})
	})

	t.Run("gives up on a stalled reader after the timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFill(nil, "")
			f.join()

			start := time.Now()
			f.drain(50 * time.Millisecond)

			if d := time.Since(start); d != 50*time.Millisecond {
				t.Fatalf("drain took %v, want 50ms", d)
			}
		})
	})
}

// serveDownload serves one GET of a Download of the origin's /blob through
// Serve, with the given Spec.Size, and returns the client's response.
func serveDownload(t *testing.T, origin http.HandlerFunc, want []byte, size int64, drain time.Duration) (*http.Response, error) {
	t.Helper()

	originSrv := httptest.NewTestServer(t, origin)

	st := memstore.New()

	var g Group

	sum := sha256.Sum256(want)
	d := &Download{
		URL:          "http://origin.example/blob",
		Client:       originSrv.Client(),
		Store:        st,
		Key:          "blob",
		Algo:         "sha256",
		NewHash:      sha256.New,
		Hex:          hex.EncodeToString(sum[:]),
		DrainTimeout: drain,
	}

	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.Serve(w, r, Spec{
			Store:     st,
			Key:       "blob",
			Fetch:     d.Fetch,
			Size:      size,
			Cached:    func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, _ bool) { _, _ = w.Write(nil) },
			Streaming: func(http.ResponseWriter, *http.Request, store.ObjectMeta, bool) {},
			Failed: func(w http.ResponseWriter, _ *http.Request, err error) {
				http.Error(w, err.Error(), http.StatusBadGateway)
			},
		})
	}))

	return srv.Client().Get("http://pkgproxy.example/blob")
}

// TestServe_KnownSizeUntailable: with Spec.Size the response is under way
// before the origin answers, so an origin that sends no Content-Length
// (nothing to tail) is answered from the committed object.
func TestServe_KnownSizeUntailable(t *testing.T) {
	content := []byte("no Content-Length from this origin")

	resp, err := serveDownload(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
		_ = http.NewResponseController(w).Flush() // chunked: no Content-Length
	}, content, int64(len(content)), 0)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading body: %v", err)
	}

	if !bytes.Equal(got, content) {
		t.Errorf("body = %q, want %q", got, content)
	}
}

// TestServe_AbandonUntailable: content that fails verification, with
// nothing to tail and the response already under way, cuts the response
// short at once: Abandon must not wait for followers that are waiting for
// the fill to finish.
func TestServe_AbandonUntailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		want := []byte("the content the hash promises")
		bad := []byte("other content of the same size")[:len(want)]

		start := time.Now()

		resp, err := serveDownload(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(bad)
			_ = http.NewResponseController(w).Flush()
		}, want, int64(len(want)), time.Hour)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = resp.Body.Close() }()

		if _, err := io.ReadAll(resp.Body); err == nil {
			t.Error("response completed, want it cut short")
		}

		if d := time.Since(start); d >= time.Hour {
			t.Errorf("took %v, want the drain skipped", d)
		}
	})
}
