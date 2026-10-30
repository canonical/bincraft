// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package lxdproxy

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
)

func TestAccessLog_Outcomes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHarness(t)
		h.handler.RevalidateTTL = time.Minute

		h.seedBlobHash("images/p/v1/rootfs.squashfs", sha256Hex("hello"), 5)

		down := false

		h.mux.HandleFunc("GET /streams/v1/index.json", func(w http.ResponseWriter, _ *http.Request) {
			if down {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}

			_, _ = w.Write([]byte(testIndexDoc))
		})
		h.mux.HandleFunc("GET /images/p/v1/rootfs.squashfs", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("hello"))
		})

		var buf bytes.Buffer

		handler := reqlog.Wrap(h.handler, slog.New(slog.NewTextHandler(&buf, nil)))
		re := regexp.MustCompile(`outcome=(\w+)`)

		const (
			index = "/lxd/images/streams/v1/index.json"
			blob  = "/lxd/images/images/p/v1/rootfs.squashfs"
		)

		steps := []struct {
			name, method, path string
			sleep              time.Duration
			down               bool
			status             int
			want               string
		}{
			{"index miss", http.MethodGet, index, 0, false, http.StatusOK, reqlog.OutcomeFetched},
			{"index fresh", http.MethodGet, index, 0, false, http.StatusOK, reqlog.OutcomeHit},
			{"index revalidated", http.MethodGet, index, 2 * time.Minute, false, http.StatusOK, reqlog.OutcomeRevalidated},
			{"index stale", http.MethodGet, index, 2 * time.Minute, true, http.StatusOK, reqlog.OutcomeStale},
			{"blob HEAD miss", http.MethodHead, blob, 0, false, http.StatusOK, reqlog.OutcomeSynthesised},
			{"blob miss", http.MethodGet, blob, 0, false, http.StatusOK, reqlog.OutcomeFetched},
			{"blob hit", http.MethodGet, blob, 0, false, http.StatusOK, reqlog.OutcomeHit},
			{"unknown blob", http.MethodGet, "/lxd/images/images/q/v1/rootfs.squashfs", 0, false, http.StatusNotFound, reqlog.OutcomeError},
		}

		for _, s := range steps {
			time.Sleep(s.sleep)

			down = s.down

			buf.Reset()

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(s.method, s.path, nil))
			synctest.Wait()

			got := ""
			if m := re.FindStringSubmatch(buf.String()); m != nil {
				got = m[1]
			}

			if rec.Code != s.status || got != s.want {
				t.Errorf("%s: status=%d outcome=%q, want %d %q", s.name, rec.Code, got, s.status, s.want)
			}
		}
	})
}
