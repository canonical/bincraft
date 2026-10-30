// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
)

// outcomeLog serves h.handler through reqlog.Wrap and returns a get that
// reports the outcome the access log recorded for the request.
func outcomeLog(t *testing.T, h *testHarness) func(path string) (status int, outcome string) {
	t.Helper()

	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))
	srv := httptest.NewTestServer(t, reqlog.Wrap(h.handler, logger))

	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyURL(mustParseURL(t, "http://pkgproxy.example"))
	client := &http.Client{Transport: tr}
	re := regexp.MustCompile(`outcome=(\w+)`)

	return func(path string) (int, string) {
		t.Helper()

		buf.Reset()

		resp, err := client.Get("http://deb.debian.org" + path)
		if err != nil {
			t.Fatal(err)
		}

		_ = mustReadAll(t, resp.Body)
		_ = resp.Body.Close()

		synctest.Wait()

		m := re.FindStringSubmatch(buf.String())
		if m == nil {
			return resp.StatusCode, ""
		}

		return resp.StatusCode, m[1]
	}
}

func TestAccessLog_Outcomes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		h.handler.RevalidateTTL = time.Minute

		h.mux.HandleFunc("/debian/pool/main/x/x_1_amd64.deb", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("deb"))
		})
		h.mux.HandleFunc("/debian/dists/bookworm/main/binary-amd64/Packages", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("Package: x\n"))
		})
		h.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("User-agent: *\n"))
		})

		get := outcomeLog(t, h)

		steps := []struct {
			name, path string
			sleep      time.Duration
			status     int
			want       string
		}{
			{"pool miss", "/debian/pool/main/x/x_1_amd64.deb", 0, http.StatusOK, "fetched"},
			{"pool hit", "/debian/pool/main/x/x_1_amd64.deb", 0, http.StatusOK, "hit"},
			{"index miss", "/debian/dists/bookworm/main/binary-amd64/Packages", 0, http.StatusOK, "fetched"},
			{"index fresh", "/debian/dists/bookworm/main/binary-amd64/Packages", 0, http.StatusOK, "hit"},
			{"index revalidated", "/debian/dists/bookworm/main/binary-amd64/Packages", 2 * time.Minute, http.StatusOK, "revalidated"},
			{"uncacheable", "/robots.txt", 0, http.StatusOK, "passthrough"},
			{"origin 404", "/debian/pool/main/x/gone_1_amd64.deb", 0, http.StatusNotFound, "error"},
		}

		for _, s := range steps {
			time.Sleep(s.sleep)

			status, got := get(s.path)
			if status != s.status || got != s.want {
				t.Errorf("%s: status=%d outcome=%q, want %d %q", s.name, status, got, s.status, s.want)
			}
		}
	})
}

func TestAccessLog_OutcomeStale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		h.handler.RevalidateTTL = time.Minute

		down := false

		h.mux.HandleFunc("/debian/dists/bookworm/main/binary-amd64/Packages", func(w http.ResponseWriter, r *http.Request) {
			if down {
				http.Error(w, "origin trouble", http.StatusServiceUnavailable)
				return
			}

			_, _ = w.Write([]byte("Package: x\n"))
		})

		get := outcomeLog(t, h)

		const path = "/debian/dists/bookworm/main/binary-amd64/Packages"

		if _, got := get(path); got != "fetched" {
			t.Fatalf("first outcome = %q", got)
		}

		down = true

		time.Sleep(2 * time.Minute)

		if status, got := get(path); status != http.StatusOK || got != "stale" {
			t.Errorf("status=%d outcome=%q, want 200 \"stale\"", status, got)
		}
	})
}

func TestAccessLog_OutcomeIsOneWord(t *testing.T) {
	// guard against an Outcome constant growing a space and breaking greps
	for _, o := range []string{
		reqlog.OutcomeHit, reqlog.OutcomeRevalidated, reqlog.OutcomeStale, reqlog.OutcomeFetched,
		reqlog.OutcomeJoined, reqlog.OutcomePassthrough, reqlog.OutcomeTunnel, reqlog.OutcomeError,
	} {
		if strings.ContainsAny(o, " =\"") {
			t.Errorf("outcome %q is not a bare word", o)
		}
	}
}
