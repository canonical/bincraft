// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package gomodproxy

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/mod/module"

	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
)

// outcomeLog serves h.handler through reqlog.Wrap and returns a get that
// reports the status and the outcome the access log recorded.
func outcomeLog(t *testing.T, h *testHarness) func(path string) (status int, outcome string) {
	t.Helper()

	var buf bytes.Buffer

	srv := httptest.NewTestServer(t, reqlog.Wrap(h.handler, slog.New(slog.NewTextHandler(&buf, nil))))
	re := regexp.MustCompile(`outcome=(\w+)`)

	return func(path string) (int, string) {
		t.Helper()

		buf.Reset()

		resp, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}

		_, _ = io.Copy(io.Discard, resp.Body)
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

		zipBytes, _ := buildModuleZip(t, module.Version{Path: testModule, Version: testVersion},
			map[string][]byte{"go.mod": testModBytes})

		down := false

		h.mux.HandleFunc("/"+testModule+"/@v/"+testVersion+".mod", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(testModBytes)
		})
		h.mux.HandleFunc("/"+testModule+"/@v/"+testVersion+".zip", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(zipBytes)
		})
		h.mux.HandleFunc("/"+testModule+"/@v/list", func(w http.ResponseWriter, _ *http.Request) {
			if down {
				http.Error(w, "upstream trouble", http.StatusServiceUnavailable)
				return
			}

			_, _ = w.Write([]byte(testVersion + "\n"))
		})

		get := outcomeLog(t, h)

		const (
			mod  = "/go/" + testModule + "/@v/" + testVersion + ".mod"
			zip  = "/go/" + testModule + "/@v/" + testVersion + ".zip"
			list = "/go/" + testModule + "/@v/list"
		)

		steps := []struct {
			name, path string
			sleep      time.Duration
			down       bool
			status     int
			want       string
		}{
			{"mod miss", mod, 0, false, http.StatusOK, reqlog.OutcomeFetched},
			{"mod hit", mod, 0, false, http.StatusOK, reqlog.OutcomeHit},
			{"zip miss", zip, 0, false, http.StatusOK, reqlog.OutcomeFetched},
			{"zip hit", zip, 0, false, http.StatusOK, reqlog.OutcomeHit},
			{"list miss", list, 0, false, http.StatusOK, reqlog.OutcomeFetched},
			{"list fresh", list, 0, false, http.StatusOK, reqlog.OutcomeHit},
			{"list revalidated", list, 2 * time.Minute, false, http.StatusOK, reqlog.OutcomeRevalidated},
			{"list stale", list, 2 * time.Minute, true, http.StatusOK, reqlog.OutcomeStale},
			{"upstream 404", "/go/" + testModule + "/@v/v9.9.9.mod", 0, false, http.StatusNotFound, reqlog.OutcomeError},
		}

		for _, s := range steps {
			time.Sleep(s.sleep)

			down = s.down

			status, got := get(s.path)
			if status != s.status || got != s.want {
				t.Errorf("%s: status=%d outcome=%q, want %d %q", s.name, status, got, s.status, s.want)
			}
		}
	})
}

// lockedBuffer is a bytes.Buffer safe for the concurrent writes of
// several requests' log lines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// TestAccessLog_OutcomeJoined checks that of two requests sharing one
// in-flight fetch of an immutable object, the one that started it is
// logged as fetched and the one that waited for it as joined.
func TestAccessLog_OutcomeJoined(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		release := make(chan struct{})

		h.mux.HandleFunc("/"+testModule+"/@v/"+testVersion+".mod", func(w http.ResponseWriter, _ *http.Request) {
			<-release

			_, _ = w.Write(testModBytes)
		})

		var buf lockedBuffer

		srv := httptest.NewTestServer(t, reqlog.Wrap(h.handler, slog.New(slog.NewTextHandler(&buf, nil))))

		var wg sync.WaitGroup

		for range 2 {
			wg.Go(func() {
				resp, err := srv.Client().Get(srv.URL + "/go/" + testModule + "/@v/" + testVersion + ".mod")
				if err != nil {
					t.Error(err)
					return
				}

				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			})
		}

		synctest.Wait()
		close(release)
		wg.Wait()
		synctest.Wait()

		// The request that fetched is fetched; the one that waited for
		// it joined.
		if fetched, joined := strings.Count(buf.String(), "outcome=fetched"), strings.Count(buf.String(), "outcome=joined"); fetched != 1 || joined != 1 {
			t.Errorf("outcomes: fetched %d, joined %d, want 1 and 1:\n%s", fetched, joined, buf.String())
		}
	})
}
