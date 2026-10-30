// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package offline

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// upstream is a fake http.RoundTripper that answers what a test says and
// counts the requests it was given.
type upstream struct {
	calls  atomic.Int64
	status atomic.Int64
	err    atomic.Pointer[error]
	header http.Header
}

func (u *upstream) RoundTrip(*http.Request) (*http.Response, error) {
	u.calls.Add(1)

	if err := u.err.Load(); err != nil {
		return nil, *err
	}

	return &http.Response{StatusCode: int(u.status.Load()), Header: u.header, Body: io.NopCloser(strings.NewReader(""))}, nil
}

func (u *upstream) fail(err error) { u.err.Store(&err) }
func (u *upstream) answer(status int) {
	u.err.Store(nil)
	u.status.Store(int64(status))
}

func newOverloadable(t *testing.T) (*Switch, *upstream, func(host string) error) {
	t.Helper()

	s, u := new(Switch), new(upstream)
	u.answer(http.StatusOK)
	s.SetMode(ModeStoreOverloaded)

	rt := s.Transport(u)

	return s, u, func(host string) error {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil)

		resp, err := rt.RoundTrip(req)
		if err == nil {
			_ = resp.Body.Close()
		}

		return err
	}
}

func TestBreaker_OpensAfterConsecutiveFailuresAndRefusesWithoutCalling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, u, get := newOverloadable(t)
		u.answer(http.StatusServiceUnavailable)

		for i := range DefaultOpenAfterCount {
			if err := get("store.example"); err != nil {
				t.Fatalf("request %d: %v, want the answer passed on", i, err)
			}
		}

		calls := u.calls.Load()

		if err := get("store.example"); !errors.Is(err, ErrOffline) || u.calls.Load() != calls {
			t.Errorf("open breaker: err = %v, upstream calls %d -> %d, want ErrOffline and no call", err, calls, u.calls.Load())
		}
	})
}

func TestBreaker_ASuccessResetsTheCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)

		for range 5 {
			u.answer(http.StatusServiceUnavailable)

			_ = get("store.example")
			_ = get("store.example")

			u.answer(http.StatusOK)

			_ = get("store.example")
		}

		if len(s.Upstreams()) != 0 {
			t.Errorf("breaker opened on failures that were never consecutive: %v", s.Upstreams())
		}
	})
}

func TestBreaker_ProbesOnceAfterMinOpenAndClosesOnSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("store.example")
		}

		time.Sleep(DefaultMinOpen - time.Second)

		if err := get("store.example"); !errors.Is(err, ErrOffline) {
			t.Fatalf("before MinOpen: err = %v, want refused", err)
		}

		time.Sleep(time.Second)
		u.answer(http.StatusOK)

		// The probe is let through, and only one: a second request while
		// it is in flight is refused.
		probe := make(chan error, 1)
		release := make(chan struct{})
		blocked := &blockingTransport{release: release, base: u}
		s2 := s.Transport(blocked)

		go func() {
			resp, err := s2.RoundTrip(httptest.NewRequest(http.MethodGet, "http://store.example/", nil))
			if err == nil {
				_ = resp.Body.Close()
			}

			probe <- err
		}()

		synctest.Wait()

		if err := get("store.example"); !errors.Is(err, ErrOffline) {
			t.Errorf("second request during the probe: err = %v, want refused", err)
		}

		close(release)

		if err := <-probe; err != nil {
			t.Fatalf("probe: %v", err)
		}

		if err := get("store.example"); err != nil {
			t.Errorf("after the probe succeeded: err = %v, want the breaker closed", err)
		}

		if len(s.Upstreams()) != 0 {
			t.Errorf("breaker still listed after recovering: %v", s.Upstreams())
		}
	})
}

// blockingTransport holds a request until released.
type blockingTransport struct {
	release chan struct{}
	base    http.RoundTripper
}

func (b *blockingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	<-b.release

	return b.base.RoundTrip(r)
}

func TestBreaker_FailedProbeReopensForTwiceAsLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, u, get := newOverloadable(t)
		u.fail(errors.New("connection refused"))

		for range DefaultOpenAfterCount {
			_ = get("store.example")
		}

		time.Sleep(DefaultMinOpen)

		if err := get("store.example"); err == nil || errors.Is(err, ErrOffline) {
			t.Fatalf("probe: err = %v, want the upstream's own error", err)
		}

		// Reopened for twice as long: not yet half open after MinOpen again.
		time.Sleep(DefaultMinOpen)

		if err := get("store.example"); !errors.Is(err, ErrOffline) {
			t.Errorf("after MinOpen again: err = %v, want still refused", err)
		}

		time.Sleep(DefaultMinOpen)

		if err := get("store.example"); errors.Is(err, ErrOffline) {
			t.Errorf("after 2*MinOpen: err = %v, want the next probe let through", err)
		}
	})
}

func TestBreaker_MaxOpenCapsTheBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		s.MinOpen, s.MaxOpen = time.Second, 4*time.Second

		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("store.example")
		}

		// Fail every probe: 1s, 2s, 4s, then 4s again.
		for _, wait := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 4 * time.Second} {
			time.Sleep(wait)

			if err := get("store.example"); errors.Is(err, ErrOffline) {
				t.Fatalf("after %v: err = %v, want a probe", wait, err)
			}
		}
	})
}

func TestBreaker_RetryAfterOpensAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, u, get := newOverloadable(t)
		u.header = http.Header{"Retry-After": {"120"}}
		u.answer(http.StatusTooManyRequests)

		_ = get("store.example")

		time.Sleep(2*time.Minute - time.Second)

		if err := get("store.example"); !errors.Is(err, ErrOffline) {
			t.Fatalf("before Retry-After: err = %v, want refused after a single 429", err)
		}

		time.Sleep(time.Second)

		if err := get("store.example"); errors.Is(err, ErrOffline) {
			t.Errorf("after Retry-After: err = %v, want a probe", err)
		}
	})
}

func TestBreaker_A429WithoutRetryAfterCountsLikeAnyFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		u.answer(http.StatusTooManyRequests)

		_ = get("store.example")
		_ = get("store.example")

		if len(s.Upstreams()) != 0 {
			t.Fatalf("breaker opened after two 429s: %v", s.Upstreams())
		}

		_ = get("store.example")

		if len(s.Upstreams()) != 1 {
			t.Errorf("breaker not open after three 429s: %v", s.Upstreams())
		}
	})
}

func TestBreaker_IsPerHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, u, get := newOverloadable(t)
		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("a.example:443")
		}

		if err := get("a.example:80"); !errors.Is(err, ErrOffline) {
			t.Errorf("another port of the same host: err = %v, want refused", err)
		}

		if err := get("b.example"); errors.Is(err, ErrOffline) {
			t.Errorf("another host: err = %v, want let through", err)
		}
	})
}

func TestBreaker_ClientHangUpIsNotTheUpstreamFailing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		u.fail(context.Canceled)

		for range 2 * DefaultOpenAfterCount {
			_ = get("store.example")
		}

		if len(s.Upstreams()) != 0 {
			t.Errorf("breaker opened on cancelled requests: %v", s.Upstreams())
		}
	})
}

func TestBreaker_OnlyWatchesInStoreOverloadedMode(t *testing.T) {
	for _, mode := range []Mode{ModeNever, ModeOffline} {
		s, u := new(Switch), new(upstream)
		u.answer(http.StatusServiceUnavailable)
		s.SetMode(mode)

		rt := s.Transport(u)

		for range 2 * DefaultOpenAfterCount {
			resp, err := rt.RoundTrip(httptest.NewRequest(http.MethodGet, "http://store.example/", nil))
			if err == nil {
				_ = resp.Body.Close()
			}
		}

		wantCalls := int64(2 * DefaultOpenAfterCount)
		if mode == ModeOffline {
			wantCalls = 0
		}

		if u.calls.Load() != wantCalls || len(s.Upstreams()) != 0 {
			t.Errorf("%v: upstream calls = %d (want %d), open breakers %v (want none)", mode, u.calls.Load(), wantCalls, s.Upstreams())
		}
	}
}

func TestDial_BreakerWatchesReachability(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := new(Switch)
		s.SetMode(ModeStoreOverloaded)

		var dials int

		dial := s.Dial(func(context.Context, string, string) (net.Conn, error) {
			dials++

			return nil, errors.New("no route to host")
		})

		for range DefaultOpenAfterCount {
			_, _ = dial(t.Context(), "tcp", "deb.example:443")
		}

		if _, err := dial(t.Context(), "tcp", "deb.example:443"); !errors.Is(err, ErrOffline) || dials != DefaultOpenAfterCount {
			t.Errorf("open: err = %v, dials = %d, want ErrOffline and no further dial", err, dials)
		}
	})
}

// fetching is a handler that fetches host through rt, as a side does, and
// answers 502 when that fails.
func fetching(rt http.RoundTripper, host string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := httptest.NewRequestWithContext(r.Context(), http.MethodGet, "http://"+host+"/", nil)

		resp, err := rt.RoundTrip(req)
		if err != nil || resp.StatusCode >= http.StatusInternalServerError {
			http.Error(w, "cannot fetch from upstream", http.StatusBadGateway)

			return
		}

		_ = resp.Body.Close()
	})
}

// downTransport always fails, as the transport to a host that is down does.
type downTransport struct{}

func (downTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("connection refused")
}

func TestMiddleware_503WhileABreakerIsOpenAndNothingCachedAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("store.example")
		}

		time.Sleep(10 * time.Second)

		rec := httptest.NewRecorder()
		Middleware(s, fetching(s.Transport(u), "store.example")).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "20" || !strings.Contains(rec.Body.String(), "overloaded") {
			t.Errorf("%d %v %q, want 503 with Retry-After 20 and the overloaded explanation", rec.Code, rec.Header(), rec.Body)
		}

		// Once the upstream answers again, a 502 is its failure, as ever.
		time.Sleep(DefaultMinOpen)

		u.answer(http.StatusOK)

		_ = get("store.example")

		rec = httptest.NewRecorder()
		Middleware(s, fetching(downTransport{}, "store.example")).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

		if rec.Code != http.StatusBadGateway {
			t.Errorf("after recovery: %d, want the 502 left alone", rec.Code)
		}
	})
}

func TestMiddleware_AHealthyHostsBadGatewayStaysOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("overloaded.example")
		}

		// healthy.example fails once: its breaker is closed, so the 502 is
		// the upstream's doing, though another host's breaker is open.
		rec := httptest.NewRecorder()
		Middleware(s, fetching(s.Transport(u), "healthy.example")).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

		if rec.Code != http.StatusBadGateway {
			t.Errorf("healthy host: %d %q, want 502", rec.Code, rec.Body)
		}

		rec = httptest.NewRecorder()
		Middleware(s, fetching(s.Transport(u), "overloaded.example")).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("overloaded host: %d %q, want 503", rec.Code, rec.Body)
		}
	})
}

func TestMiddleware_RetryAfterIsTheRefusedHosts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		u.answer(http.StatusTooManyRequests)
		u.header = http.Header{"Retry-After": {"300"}}

		_ = get("slow.example")

		u.header = http.Header{"Retry-After": {"40"}}

		_ = get("quick.example")

		for host, want := range map[string]string{"slow.example": "300", "quick.example": "40"} {
			rec := httptest.NewRecorder()
			Middleware(s, fetching(s.Transport(u), host)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

			if got := rec.Header().Get("Retry-After"); rec.Code != http.StatusServiceUnavailable || got != want {
				t.Errorf("%s: %d Retry-After %q, want 503 and %q", host, rec.Code, got, want)
			}
		}
	})
}

func TestBreaker_AStaleRequestIsNotTheProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)

		// A slow request starts while the upstream still answers...
		release := make(chan struct{})
		slow := s.Transport(&blockingTransport{release: release, base: u})
		done := make(chan error, 1)

		go func() {
			resp, err := slow.RoundTrip(httptest.NewRequest(http.MethodGet, "http://store.example/", nil))
			if err == nil {
				_ = resp.Body.Close()
			}

			done <- err
		}()

		synctest.Wait()

		// ...the upstream starts failing and the breaker opens...
		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("store.example")
		}

		// ...and the slow request finishes with a success. That is not the
		// probe's answer: the breaker stays open.
		u.answer(http.StatusOK)
		close(release)

		if err := <-done; err != nil {
			t.Fatal(err)
		}

		if len(s.Upstreams()) != 1 {
			t.Fatalf("after a stale success: breakers %v, want it still open", s.Upstreams())
		}

		// A stale failure while the probe is in flight is not the probe's
		// answer either: the probe's success still closes the breaker.
		time.Sleep(DefaultMinOpen)

		probeRelease := make(chan struct{})
		probing := s.Transport(&blockingTransport{release: probeRelease, base: u})
		probeDone := make(chan error, 1)

		go func() {
			resp, err := probing.RoundTrip(httptest.NewRequest(http.MethodGet, "http://store.example/", nil))
			if err == nil {
				_ = resp.Body.Close()
			}

			probeDone <- err
		}()

		synctest.Wait()

		s.report("store.example", 0, true, 0, errors.New("stale"))

		close(probeRelease)

		if err := <-probeDone; err != nil {
			t.Fatal(err)
		}

		if len(s.Upstreams()) != 0 {
			t.Errorf("probe succeeded after a stale failure: breaker still listed: %v", s.Upstreams())
		}
	})
}

func TestBreaker_LongOutagesDoNotOverflowTheBackoff(t *testing.T) {
	s := new(Switch)

	for level := range 200 {
		if d := s.openFor(level); d < DefaultMinOpen || d > DefaultMaxOpen {
			t.Fatalf("openFor(%d) = %v, want between %v and %v", level, d, DefaultMinOpen, DefaultMaxOpen)
		}
	}

	if d := s.openFor(0); d != DefaultMinOpen {
		t.Errorf("openFor(0) = %v, want MinOpen", d)
	}

	s.MinOpen, s.MaxOpen = time.Second, math.MaxInt64

	if d := s.openFor(100); d != math.MaxInt64 {
		t.Errorf("openFor(100) with a huge cap = %v, want it capped, not wrapped", d)
	}

	// End to end: fail many probes in a row; every failed probe must leave
	// the breaker open, not half open on the very next request.
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		s.MinOpen, s.MaxOpen = time.Second, time.Minute

		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("store.example")
		}

		for range 60 {
			time.Sleep(time.Minute)

			_ = get("store.example")

			if err := get("store.example"); !errors.Is(err, ErrOffline) {
				t.Fatalf("right after a failed probe: err = %v, want refused", err)
			}
		}
	})
}

func TestMiddleware_InOfflineModeEvery502IsA503(t *testing.T) {
	s := new(Switch)
	s.SetMode(ModeOffline)

	rec := httptest.NewRecorder()
	Middleware(s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "cannot fetch from upstream", http.StatusBadGateway)
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "offline") {
		t.Errorf("%d %v %q, want 503 with the offline explanation", rec.Code, rec.Header(), rec.Body)
	}
}

// TestMiddleware_RetryAfterOnlyWhereRetryingCanHelp pins the header per mode
// and per answer: a breaker's time left is worth waiting for, offline mode
// is not, and apt 3 waits for a Retry-After on a 503 at every miss (#72).
func TestMiddleware_RetryAfterOnlyWhereRetryingCanHelp(t *testing.T) {
	// failedDependency stands in for the snap side's answer, which is not
	// a 503 (snapproxy.RefusedAnswer).
	failedDependency := func(*http.Request, time.Duration, Mode) (int, string, string) {
		return http.StatusFailedDependency, "application/json", "{}"
	}

	for _, answer := range []struct {
		name   string
		answer Answer
		status int
	}{
		{"plain", PlainAnswer, http.StatusServiceUnavailable},
		{"failed dependency", failedDependency, http.StatusFailedDependency},
	} {
		for _, mode := range []struct {
			mode Mode
			want string
		}{
			{ModeOffline, ""},
			{ModeStoreOverloaded, "20"},
		} {
			synctest.Test(t, func(t *testing.T) {
				s, u, get := newOverloadable(t)
				u.answer(http.StatusServiceUnavailable)

				for range DefaultOpenAfterCount {
					_ = get("store.example")
				}

				time.Sleep(10 * time.Second)
				s.SetMode(mode.mode)

				rec := httptest.NewRecorder()
				MiddlewareAnswer(s, fetching(s.Transport(u), "store.example"), answer.answer).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

				got, has := rec.Header()["Retry-After"]
				if rec.Code != answer.status || (mode.want == "") == has || (has && got[0] != mode.want) {
					t.Errorf("%s answer in mode %v: %d Retry-After %q, want %d and %q", answer.name, mode.mode, rec.Code, got, answer.status, mode.want)
				}
			})
		}
	}
}

func TestBreaker_OnlyOverloadStatusesCount(t *testing.T) {
	for status, wantOpen := range map[int]bool{
		http.StatusInternalServerError: false,
		http.StatusNotImplemented:      false,
		http.StatusNotFound:            false,
		http.StatusTooManyRequests:     true,
		http.StatusBadGateway:          true,
		http.StatusServiceUnavailable:  true,
		http.StatusGatewayTimeout:      true,
	} {
		synctest.Test(t, func(t *testing.T) {
			s, u, get := newOverloadable(t)
			u.answer(status)

			for range 2 * DefaultOpenAfterCount {
				_ = get("store.example")
			}

			if open := len(s.Upstreams()) == 1; open != wantOpen {
				t.Errorf("status %d: breaker open = %v, want %v", status, open, wantOpen)
			}
		})
	}
}

func TestDial_ASuccessDoesNotCloseABreakerHTTPOpened(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("store.example")
		}

		time.Sleep(DefaultMinOpen)

		// A tunnel to the same host, by a client that has nothing to do
		// with the requests that failed, connects.
		dial := s.Dial(func(context.Context, string, string) (net.Conn, error) {
			c, _ := net.Pipe()

			return c, nil
		})

		conn, err := dial(t.Context(), "tcp", "store.example:443")
		if err != nil {
			t.Fatal(err)
		}

		_ = conn.Close()

		if len(s.Upstreams()) != 1 {
			t.Fatalf("breaker = %v, want it still not closed", s.Upstreams())
		}

		// The dial was the probe, and gave it up: a request is the next.
		u.answer(http.StatusOK)

		if err := get("store.example"); err != nil {
			t.Errorf("request after the dial: %v, want it let through as the probe", err)
		}

		if len(s.Upstreams()) != 0 {
			t.Errorf("breaker = %v, want it closed by the request's answer", s.Upstreams())
		}
	})
}

func TestMiddleware_ARequestSharingARefusedFetchIsA503(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("store.example")
		}

		// A fetch shared with another request's was made with that one's
		// context: its error is what says it was refused.
		shared := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			NoteRefused(r.Context())
			http.Error(w, "cannot fetch from upstream", http.StatusBadGateway)
		})

		rec := httptest.NewRecorder()
		Middleware(s, shared).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "30" {
			t.Errorf("noted as refused: %d %v, want 503 with Retry-After 30", rec.Code, rec.Header())
		}
	})
}

func TestMode_ParseAndString(t *testing.T) {
	for _, m := range []Mode{ModeNever, ModeStoreOverloaded, ModeOffline} {
		got, err := ParseMode(m.String())
		if err != nil || got != m {
			t.Errorf("ParseMode(%q) = %v, %v, want %v", m, got, err, m)
		}
	}

	if _, err := ParseMode("airplane"); err == nil {
		t.Error("ParseMode accepted an unknown mode")
	}
}

func TestSwitch_LeavingStoreOverloadedForgetsTheBreakers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, u, get := newOverloadable(t)
		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("store.example")
		}

		s.SetMode(ModeNever)
		s.SetMode(ModeStoreOverloaded)

		if len(s.Upstreams()) != 0 {
			t.Errorf("breakers survived a mode change: %v", s.Upstreams())
		}
	})
}

func TestSwitch_RefusingWhileOfflineOrABreakerIsOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var nilSwitch *Switch
		if nilSwitch.Refusing("store.example") {
			t.Error("nil switch: refusing, want not")
		}

		s, u, get := newOverloadable(t)

		s.SetMode(ModeNever)

		if s.Refusing("store.example") {
			t.Error("ModeNever: refusing, want not")
		}

		s.SetMode(ModeOffline)

		if !s.Refusing("store.example") {
			t.Error("ModeOffline: not refusing, want refusing")
		}

		s.SetMode(ModeStoreOverloaded)

		if s.Refusing("store.example") {
			t.Error("closed breaker: refusing, want not")
		}

		u.answer(http.StatusServiceUnavailable)

		for range DefaultOpenAfterCount {
			_ = get("store.example")
		}

		// The breaker is per host, whatever the port.
		if !s.Refusing("store.example") || !s.Refusing("store.example:443") {
			t.Error("open breaker: not refusing, want refusing")
		}

		if s.Refusing("other.example") {
			t.Error("another host: refusing, want not")
		}

		// Half open: the next request is the probe, so it is not refused.
		time.Sleep(DefaultMinOpen)

		if s.Refusing("store.example") {
			t.Error("half-open breaker: refusing, want not")
		}
	})
}

// TestSwitch_State checks the snapshot the stats API serves: the mode,
// and the upstreams a breaker is not closed for, sorted by host, with the
// time to their probe, and an empty list, never nil, when there are none.
func TestSwitch_State(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var nilSwitch *Switch
		if st := nilSwitch.State(); st.Mode != "never" || st.Upstreams == nil || len(st.Upstreams) != 0 || st.Refusing() {
			t.Errorf("nil switch: State() = %#v", st)
		}

		s, u, get := newOverloadable(t)
		if st := s.State(); st.Mode != "store-overloaded" || st.Upstreams == nil || len(st.Upstreams) != 0 || st.Refusing() {
			t.Errorf("no breaker open: State() = %#v", st)
		}

		u.header = http.Header{"Retry-After": {"120"}}
		u.answer(http.StatusTooManyRequests)

		_ = get("store.example")

		time.Sleep(time.Minute)

		_ = get("archive.example:8080")

		st := s.State()
		want := []UpstreamState{
			{Host: "archive.example", State: UpstreamOpen, RetryInSeconds: 120},
			{Host: "store.example", State: UpstreamOpen, RetryInSeconds: 60},
		}

		if st.Mode != "store-overloaded" || !slices.Equal(st.Upstreams, want) || !st.Refusing() {
			t.Errorf("two breakers open: State() = %#v, want upstreams %#v", st, want)
		}

		if got := s.Upstreams(); !slices.Equal(got, want) {
			t.Errorf("Upstreams() = %#v, want %#v", got, want)
		}

		time.Sleep(time.Minute + time.Millisecond)

		// Rounded up: 59.999 s are left.
		want[0].RetryInSeconds = 60
		want[1] = UpstreamState{Host: "store.example", State: UpstreamHalfOpen}

		if st := s.State(); !slices.Equal(st.Upstreams, want) {
			t.Errorf("after store.example's time is up: State() = %#v, want upstreams %#v", st, want)
		}

		s.SetMode(ModeOffline)

		if st := s.State(); st.Mode != "offline" || st.Upstreams == nil || len(st.Upstreams) != 0 || !st.Refusing() {
			t.Errorf("offline: State() = %#v", st)
		}
	})
}
