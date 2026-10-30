// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package offline

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSwitch_NilAndZeroValueAreOnline(t *testing.T) {
	var nilSwitch *Switch

	for name, s := range map[string]*Switch{"nil": nilSwitch, "zero": new(Switch)} {
		if s.On() {
			t.Errorf("%s switch is on", name)
		}

		if got := s.TTL(time.Minute); got != time.Minute {
			t.Errorf("%s switch TTL = %v, want the TTL given", name, got)
		}
	}
}

func TestSwitch_TTLIsFrozenOnlyWhileOn(t *testing.T) {
	s := new(Switch)
	s.Set(true)

	if got := s.TTL(time.Minute); got != Frozen {
		t.Errorf("offline TTL = %v, want Frozen", got)
	}

	s.Set(false)

	if got := s.TTL(time.Minute); got != time.Minute {
		t.Errorf("online again TTL = %v, want the TTL given", got)
	}
}

type countingTransport struct{ calls int }

func (c *countingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	c.calls++

	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

func TestTransport_RefusesWithoutCallingBaseWhileOn(t *testing.T) {
	s, base := new(Switch), new(countingTransport)
	rt := s.Transport(base)

	do := func() (*http.Response, error) {
		return rt.RoundTrip(httptest.NewRequest(http.MethodGet, "http://example.com/", nil))
	}

	if _, err := do(); err != nil || base.calls != 1 {
		t.Fatalf("online: err = %v, base calls = %d, want the request passed on", err, base.calls)
	}

	s.Set(true)

	if _, err := do(); !errors.Is(err, ErrOffline) || base.calls != 1 {
		t.Errorf("offline: err = %v, base calls = %d, want ErrOffline and no call", err, base.calls)
	}
}

func TestDial_RefusesWithoutCallingBaseWhileOn(t *testing.T) {
	s := new(Switch)
	calls := 0
	dial := s.Dial(func(context.Context, string, string) (net.Conn, error) {
		calls++

		return nil, io.EOF
	})

	if _, err := dial(t.Context(), "tcp", "example.com:443"); !errors.Is(err, io.EOF) || calls != 1 {
		t.Fatalf("online: err = %v, calls = %d, want the dial passed on", err, calls)
	}

	s.Set(true)

	if _, err := dial(t.Context(), "tcp", "example.com:443"); !errors.Is(err, ErrOffline) || calls != 1 {
		t.Errorf("offline: err = %v, calls = %d, want ErrOffline and no dial", err, calls)
	}
}

func TestMiddleware(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = io.WriteString(w, "fine")
		case "/gone":
			http.Error(w, "nope", http.StatusNotFound)
		default:
			http.Error(w, "cannot fetch from upstream: dial failed", http.StatusBadGateway)
		}
	})

	for _, tc := range []struct {
		name, path string
		on         bool
		wantCode   int
		wantBody   string
	}{
		{"online 502 is left alone", "/fail", false, http.StatusBadGateway, "cannot fetch from upstream: dial failed\n"},
		{"offline 502 becomes 503", "/fail", true, http.StatusServiceUnavailable, "pkgproxy is offline"},
		{"offline 200 is left alone", "/ok", true, http.StatusOK, "fine"},
		{"offline 404 is left alone", "/gone", true, http.StatusNotFound, "nope\n"},
	} {
		s := new(Switch)
		s.Set(tc.on)

		rec := httptest.NewRecorder()
		Middleware(s, handler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))

		if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantBody) {
			t.Errorf("%s: %d %q, want %d containing %q", tc.name, rec.Code, rec.Body, tc.wantCode, tc.wantBody)
		}

		if tc.wantCode == http.StatusServiceUnavailable {
			if rec.Header().Get("Retry-After") != "" || strings.Contains(rec.Body.String(), "dial failed") || rec.Header().Get("Content-Length") != "" {
				t.Errorf("%s: headers %v body %q, want no Retry-After (offline), no leftover of the 502 and no stale Content-Length", tc.name, rec.Header(), rec.Body)
			}
		}
	}
}

func TestMode_StringAndParseModeAreInverse(t *testing.T) {
	for _, tc := range []struct {
		mode Mode
		name string
	}{
		{ModeNever, "never"},
		{ModeOffline, "offline"},
	} {
		if got := tc.mode.String(); got != tc.name {
			t.Errorf("Mode(%d).String() = %q, want %q", tc.mode, got, tc.name)
		}

		got, err := ParseMode(tc.name)
		if err != nil || got != tc.mode {
			t.Errorf("ParseMode(%q) = %v, %v, want %v", tc.name, got, err, tc.mode)
		}
	}
}

func TestMode_UnknownValuesFallBackToNever(t *testing.T) {
	if got := Mode(42).String(); got != "never" {
		t.Errorf("Mode(42).String() = %q, want never, the safe default", got)
	}
}

func TestParseMode_RejectsAnUnknownName(t *testing.T) {
	for _, name := range []string{"", "on", "Offline", "never "} {
		got, err := ParseMode(name)
		if err == nil {
			t.Errorf("ParseMode(%q) = %v, want an error", name, got)

			continue
		}

		if got != ModeNever {
			t.Errorf("ParseMode(%q) = %v alongside the error, want ModeNever", name, got)
		}

		if !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "never") || !strings.Contains(err.Error(), "offline") {
			t.Errorf("ParseMode(%q) error %q, want it to name the input and the valid modes", name, err)
		}
	}
}

// pipeHijacker is a ResponseWriter that can be hijacked, like the one the
// real server hands the CONNECT tunnel.
type pipeHijacker struct {
	http.ResponseWriter

	conn net.Conn
}

func (h *pipeHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return h.conn, bufio.NewReadWriter(bufio.NewReader(h.conn), bufio.NewWriter(h.conn)), nil
}

// The rewriter must not hide what the wrapped writer supports: the CONNECT
// tunnel hijacks the connection through it, and streaming paths flush.
func TestMiddleware_KeepsHijackAndFlushOfTheWrappedWriter(t *testing.T) {
	s := new(Switch)
	s.Set(true)

	client, server := net.Pipe()

	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
	})

	var hijacked net.Conn

	handler := Middleware(s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("Hijack through the middleware: %v", err)

			return
		}

		hijacked = conn

		if rw == nil {
			t.Error("Hijack returned no ReadWriter")
		}
	}))

	handler.ServeHTTP(&pipeHijacker{ResponseWriter: httptest.NewRecorder(), conn: server}, httptest.NewRequest(http.MethodConnect, "/", nil))

	if hijacked != server {
		t.Errorf("hijacked %v, want the wrapped writer's connection", hijacked)
	}

	rec := httptest.NewRecorder()

	Middleware(s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "chunk")

		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("Flush through the middleware: %v", err)
		}
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if !rec.Flushed {
		t.Error("Flush did not reach the wrapped writer")
	}
}

func TestMiddleware_HijackNeedsAWrappedHijacker(t *testing.T) {
	s := new(Switch)
	s.Set(true)

	// httptest.ResponseRecorder cannot be hijacked.
	handler := Middleware(s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("the middleware's writer does not offer Hijack")

			return
		}

		conn, rw, err := hj.Hijack()
		if err == nil || conn != nil || rw != nil {
			t.Errorf("Hijack = %v, %v, %v, want only an error", conn, rw, err)

			return
		}

		if !strings.Contains(err.Error(), "cannot take over the connection") {
			t.Errorf("Hijack error %q, want it to say what cannot be done", err)
		}
	}))

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodConnect, "/", nil))
}

func TestMiddleware_UnwrapReturnsTheWrappedWriter(t *testing.T) {
	s := new(Switch)
	s.Set(true)

	rec := httptest.NewRecorder()

	Middleware(s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			t.Error("the middleware's writer has no Unwrap")

			return
		}

		if got := u.Unwrap(); got != http.ResponseWriter(rec) {
			t.Errorf("Unwrap = %v, want the wrapped writer", got)
		}
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
}

// A dropped body of the 502 must not leak into the 503, and must report
// itself as written so the handler does not see a short write.
func TestMiddleware_DropsTheBodyOfTheReplaced502(t *testing.T) {
	s := new(Switch)
	s.Set(true)

	rec := httptest.NewRecorder()

	Middleware(s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)

		n, err := io.WriteString(w, "origin said no")
		if n != len("origin said no") || err != nil {
			t.Errorf("Write = %d, %v, want a full, successful write", n, err)
		}
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "origin said no") {
		t.Errorf("%d %q, want the 503 without the 502's body", rec.Code, rec.Body)
	}
}

// TestSwitch_Automatic pins the automatic override: it has the switch
// offline whatever the configured mode, SetMode ends it, SetConfiguredMode
// does not, and UpdateAutomatic does not start one.
func TestSwitch_Automatic(t *testing.T) {
	var s Switch

	s.SetMode(ModeStoreOverloaded)
	s.SetAutomatic(AutomaticNoNetwork)

	if !s.On() || s.ConfiguredMode() != ModeStoreOverloaded || s.Automatic() != AutomaticNoNetwork {
		t.Fatalf("override: mode %s, configured %s, automatic %q", s.Mode(), s.ConfiguredMode(), s.Automatic())
	}

	s.UpdateAutomatic(AutomaticAirplaneMode)
	s.SetConfiguredMode(ModeNever)

	if !s.On() || s.ConfiguredMode() != ModeNever || s.Automatic() != AutomaticAirplaneMode {
		t.Fatalf("kept override: mode %s, configured %s, automatic %q", s.Mode(), s.ConfiguredMode(), s.Automatic())
	}

	s.SetAutomatic("")

	if s.Mode() != ModeNever {
		t.Fatalf("after the override: mode %s, want %s", s.Mode(), ModeNever)
	}

	s.SetAutomatic(AutomaticNoNetwork)
	s.SetMode(ModeStoreOverloaded)

	if s.Mode() != ModeStoreOverloaded || s.Automatic() != "" {
		t.Fatalf("SetMode did not end the override: mode %s, automatic %q", s.Mode(), s.Automatic())
	}

	s.UpdateAutomatic(AutomaticAirplaneMode)

	if s.Automatic() != "" || s.On() {
		t.Fatal("UpdateAutomatic started an override")
	}

	var nilSwitch *Switch
	if nilSwitch.Automatic() != "" || nilSwitch.ConfiguredMode() != ModeNever {
		t.Error("a nil Switch is not ModeNever without an override")
	}
}

// TestSwitch_EpochChangesWithTheModeInEffect: a new epoch starts when the
// mode in effect changes, by hand or with the host's network, and not when
// it is set to what it already is.
func TestSwitch_EpochChangesWithTheModeInEffect(t *testing.T) {
	var s Switch

	epoch := s.Epoch()
	step := func(what string, change func(), changes bool) {
		t.Helper()
		change()

		if got := s.Epoch() != epoch; got != changes {
			t.Errorf("%s: new epoch = %v, want %v", what, got, changes)
		}

		epoch = s.Epoch()
	}

	step("same mode", func() { s.SetMode(ModeNever) }, false)
	step("store-overloaded", func() { s.SetMode(ModeStoreOverloaded) }, true)
	step("re-applied", func() { s.SetConfiguredMode(ModeStoreOverloaded) }, false)
	step("no network", func() { s.SetAutomatic(AutomaticNoNetwork) }, true)
	step("configured while offline", func() { s.SetConfiguredMode(ModeNever) }, false)
	step("network back", func() { s.SetAutomatic("") }, true)

	var nilSwitch *Switch
	if nilSwitch.Epoch() != 0 {
		t.Error("a nil Switch has an epoch")
	}
}
