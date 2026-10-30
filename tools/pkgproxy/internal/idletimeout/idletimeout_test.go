// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package idletimeout_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/idletimeout"
)

// timeout is a realistic one: the tests run in synctest bubbles, where
// waiting for it takes no real time.
const timeout = 30 * time.Second

// upstream serves the handler on an in-memory test server and returns a
// client that reaches it through an idletimeout.Transport with the given
// timeout. release is closed at cleanup, before the server is, to unblock
// any handler still stalling.
func upstream(t *testing.T, timeout time.Duration, handler func(w http.ResponseWriter, r *http.Request, release <-chan struct{})) (*http.Client, string) {
	t.Helper()

	release := make(chan struct{})
	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler(w, r, release)
	}))

	t.Cleanup(func() { close(release) })

	return &http.Client{Transport: &idletimeout.Transport{Base: srv.Client().Transport, Timeout: timeout}}, "http://upstream.example/"
}

func TestStalledBeforeHeaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, url := upstream(t, timeout, func(w http.ResponseWriter, r *http.Request, release <-chan struct{}) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})

		start := time.Now()

		resp, err := client.Get(url)
		if err == nil {
			_ = resp.Body.Close()

			t.Fatal("request succeeded, want it to fail for making no progress")
		}

		if !errors.Is(err, idletimeout.ErrStalled) {
			t.Errorf("err = %v, want one wrapping ErrStalled", err)
		}

		if d := time.Since(start); d != timeout {
			t.Errorf("took %v to give up, want %v", d, timeout)
		}
	})
}

func TestStalledMidBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, url := upstream(t, timeout, func(w http.ResponseWriter, r *http.Request, release <-chan struct{}) {
			w.Header().Set("Content-Length", "10")
			_, _ = w.Write([]byte("01234"))
			w.(http.Flusher).Flush()

			select {
			case <-release:
			case <-r.Context().Done():
			}
		})

		resp, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = resp.Body.Close() }()

		got, err := io.ReadAll(resp.Body)
		if !errors.Is(err, idletimeout.ErrStalled) {
			t.Errorf("err = %v, want one wrapping ErrStalled", err)
		}

		if string(got) != "01234" {
			t.Errorf("read %q before the stall, want %q", got, "01234")
		}

		if want := timeout.String(); !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to name the timeout %s", err, want)
		}
	})
}

// TestSlowButSteadyUpstream: an upstream that takes several timeouts in
// total, but never goes quiet for a whole one, is not cut off.
func TestSlowButSteadyUpstream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const chunks = 6

		client, url := upstream(t, timeout, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
			time.Sleep(timeout / 2)

			for range chunks {
				_, _ = w.Write([]byte("x"))
				w.(http.Flusher).Flush()
				time.Sleep(timeout / 2)
			}
		})

		resp, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = resp.Body.Close() }()

		got, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("slow but steady upstream cut off: %v", err)
		}

		if len(got) != chunks {
			t.Errorf("read %d bytes, want %d", len(got), chunks)
		}
	})
}

// TestSlowConsumer: time the caller spends between reads does not count
// against the upstream.
func TestSlowConsumer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, url := upstream(t, timeout, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
			_, _ = w.Write([]byte("0123456789"))
		})

		resp, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = resp.Body.Close() }()

		var got []byte

		buf := make([]byte, 2)

		for {
			n, err := resp.Body.Read(buf)
			got = append(got, buf[:n]...)

			if errors.Is(err, io.EOF) {
				break
			}

			if err != nil {
				t.Fatalf("slow consumer cut off after %q: %v", got, err)
			}

			time.Sleep(2 * timeout)
		}

		if string(got) != "0123456789" {
			t.Errorf("read %q, want %q", got, "0123456789")
		}
	})
}

func TestZeroTimeoutDisabled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, url := upstream(t, 0, func(w http.ResponseWriter, r *http.Request, _ <-chan struct{}) {
			time.Sleep(2 * timeout)

			_, _ = w.Write([]byte("late"))
		})

		resp, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = resp.Body.Close() }()

		if got, err := io.ReadAll(resp.Body); err != nil || string(got) != "late" {
			t.Errorf("got %q, %v; want %q with the check disabled", got, err, "late")
		}
	})
}

// closeCounter is a RoundTripper that counts CloseIdleConnections calls.
type closeCounter struct {
	http.RoundTripper
	closed int
}

func (c *closeCounter) CloseIdleConnections() { c.closed++ }

func TestCloseIdleConnections(t *testing.T) {
	base := &closeCounter{RoundTripper: http.DefaultTransport}
	client := &http.Client{Transport: &idletimeout.Transport{Base: base, Timeout: timeout}}

	client.CloseIdleConnections()

	if base.closed != 1 {
		t.Errorf("Base.CloseIdleConnections called %d times, want 1", base.closed)
	}
}
