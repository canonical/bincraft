// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package reqlog

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// syncBuf is a bytes.Buffer safe for concurrent Write (the server
// goroutine, via the test's slog.Logger) and String (the test goroutine)
// calls — TestWrap_Hijack's log line lands on a separate goroutine from
// the one asserting on it, and go test -race would otherwise flag a
// plain bytes.Buffer here.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.buf.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.buf.String()
}

func testLogger(buf *syncBuf) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, nil))
}

func TestWrap_LogsMethodURLStatusAndBytes(t *testing.T) {
	var buf syncBuf

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("hello"))
	})

	srv := httptest.NewServer(Wrap(next, testLogger(&buf)))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/some/path")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusTeapot {
		t.Fatalf("got status %d, want %d", resp.StatusCode, http.StatusTeapot)
	}

	line := buf.String()
	for _, want := range []string{"method=GET", "url=/some/path", "status=418", "bytes=5"} {
		if !strings.Contains(line, want) {
			t.Errorf("log line %q missing %q", line, want)
		}
	}
}

func TestWrap_DefaultStatusIsOKWhenWriteHeaderNeverCalled(t *testing.T) {
	var buf syncBuf

	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	srv := httptest.NewServer(Wrap(next, testLogger(&buf)))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if !strings.Contains(buf.String(), "status=200") {
		t.Errorf("log line %q missing status=200", buf.String())
	}
}

// TestWrap_Hijack verifies a wrapped handler that hijacks the connection
// (as proxy.Handler's CONNECT tunnel does) still works through Wrap — a
// naive ResponseWriter wrapper that doesn't forward http.Hijacker would
// break CONNECT.
func TestWrap_Hijack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var buf syncBuf

		next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hijacker, ok := w.(http.Hijacker)
			if !ok {
				t.Error("ResponseWriter does not support hijacking")
				return
			}

			conn, _, err := hijacker.Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}

			defer func() { _ = conn.Close() }()

			_, _ = conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		})

		srv := httptest.NewTestServer(t, Wrap(next, testLogger(&buf)))

		conn, err := srv.Client().Transport.(*http.Transport).DialContext(t.Context(), "tcp", "example.com:80")
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = conn.Close() }()

		if _, err := fmt.Fprintf(conn, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n"); err != nil {
			t.Fatal(err)
		}

		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("got status %d, want 200", resp.StatusCode)
		}

		// The server logs after next.ServeHTTP returns, which races the
		// client's own read of the hijacked bytes above (both happen once
		// the handler writes its response): wait for the server to settle.
		synctest.Wait()

		if !strings.Contains(buf.String(), "status=200") {
			t.Errorf("log line %q missing status=200", buf.String())
		}
	})
}

func TestLoggingWriter_HijackUnsupported(t *testing.T) {
	lw := &loggingWriter{ResponseWriter: httptest.NewRecorder(), status: http.StatusOK}

	if _, _, err := lw.Hijack(); err == nil {
		t.Fatal("expected an error hijacking a non-Hijacker ResponseWriter")
	}
}

func TestLoggingWriter_Flush(t *testing.T) {
	rec := httptest.NewRecorder()
	lw := &loggingWriter{ResponseWriter: rec, status: http.StatusOK}

	lw.Flush()

	if !rec.Flushed {
		t.Error("Flush did not reach the underlying ResponseWriter")
	}
}

func TestWrap_LogsHandlerSetByNext(t *testing.T) {
	var buf syncBuf

	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		SetHandler(r, "snap")
		SetHandler(r, "docker") // the last call wins
	})

	Wrap(next, testLogger(&buf)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v2/", nil))

	if line := buf.String(); !strings.Contains(line, "handler=docker") {
		t.Errorf("log line %q missing handler=docker", line)
	}
}

func TestWrap_OmitsHandlerWhenNoneSet(t *testing.T) {
	var buf syncBuf

	Wrap(http.NotFoundHandler(), testLogger(&buf)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	if line := buf.String(); strings.Contains(line, "handler=") {
		t.Errorf("log line %q has a handler attribute nobody set", line)
	}
}

func TestSetHandler_OutsideWrapIsNoop(t *testing.T) {
	SetHandler(httptest.NewRequest(http.MethodGet, "/", nil), "apt") // must not panic
}

// TestWrap_WriteDeadline: a wrapped handler can still set write deadlines
// through http.ResponseController.
func TestWrap_WriteDeadline(t *testing.T) {
	errc := make(chan error, 1)

	srv := httptest.NewServer(Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		errc <- http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Minute))
	}), testLogger(&syncBuf{})))
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if err := <-errc; err != nil {
		t.Errorf("SetWriteDeadline through Wrap: %v", err)
	}
}

func TestWrap_LogsOutcomeSetByNext(t *testing.T) {
	var buf syncBuf

	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		SetOutcome(r, OutcomeHit)
		SetOutcome(r, OutcomeFetched) // the last call wins
	})

	Wrap(next, testLogger(&buf)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	if line := buf.String(); !strings.Contains(line, "outcome=fetched") {
		t.Errorf("log line %q missing outcome=fetched", line)
	}
}

func TestWrap_OutcomeDefaults(t *testing.T) {
	var buf syncBuf

	Wrap(http.NotFoundHandler(), testLogger(&buf)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	if line := buf.String(); !strings.Contains(line, "outcome=error") {
		t.Errorf("log line %q missing outcome=error for a 404 nothing claimed", line)
	}

	buf = syncBuf{}

	Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), testLogger(&buf)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	if line := buf.String(); strings.Contains(line, "outcome=") {
		t.Errorf("log line %q has an outcome nobody set", line)
	}
}

func TestSetOutcome_OutsideWrapIsNoop(t *testing.T) {
	SetOutcome(httptest.NewRequest(http.MethodGet, "/", nil), OutcomeHit) // must not panic
}

func TestWrap_LogsAttrsSetByNext(t *testing.T) {
	var buf syncBuf

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		// After the response: what the handler went on to do.
		SetAttr(r, "assertions_fetched", 4)
		SetAttr(r, "chains_incomplete", 0)
	})

	Wrap(next, testLogger(&buf)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	if line := buf.String(); !strings.Contains(line, " assertions_fetched=4 chains_incomplete=0") {
		t.Errorf("log line %q missing the attributes set by the handler", line)
	}
}

func TestSetAttr_OutsideWrapIsNoop(t *testing.T) {
	SetAttr(httptest.NewRequest(http.MethodGet, "/", nil), "k", 1) // must not panic
}

func TestWrap_ServerErrorLogsAtErrorLevelWithBody(t *testing.T) {
	var buf syncBuf

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "store: object not found", http.StatusInternalServerError)
	})

	srv := httptest.NewServer(Wrap(next, testLogger(&buf)))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/v2/snaps/info/snapd")
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	out := buf.String()
	for _, want := range []string{"level=ERROR", `response="store: object not found"`, "status=500"} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q does not contain %q", out, want)
		}
	}
}

func TestWrap_ServerErrorBodyIsTruncated(t *testing.T) {
	var buf syncBuf

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(strings.Repeat("x", 2*maxLoggedBody)))
	})

	srv := httptest.NewServer(Wrap(next, testLogger(&buf)))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if got, _ := responseAttr(buf.String()); got != strings.Repeat("x", maxLoggedBody) {
		t.Errorf("log does not hold exactly %d bytes of body: %q", maxLoggedBody, buf.String())
	}
}

func TestWrap_ClientErrorBodyIsNotLogged(t *testing.T) {
	var buf syncBuf

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	})

	srv := httptest.NewServer(Wrap(next, testLogger(&buf)))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if out := buf.String(); strings.Contains(out, "response=") || strings.Contains(out, "level=ERROR") {
		t.Errorf("unexpected detail in log %q", out)
	}
}

var responseRe = regexp.MustCompile(`\bresponse=("(?:[^"\\]|\\.)*"|\S*)`)

// responseAttr returns the value of the response attribute of a text-format
// log line, wherever it is in the line.
func responseAttr(line string) (string, bool) {
	m := responseRe.FindStringSubmatch(line)
	if m == nil {
		return "", false
	}

	if v, err := strconv.Unquote(m[1]); err == nil {
		return v, true
	}

	return m[1], true
}

// serve5xx runs h as a Wrap-ped handler and returns the log line.
func serve5xx(t *testing.T, h http.HandlerFunc) string {
	t.Helper()

	var buf syncBuf

	srv := httptest.NewServer(Wrap(h, testLogger(&buf)))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	return buf.String()
}

func TestWrap_ServerErrorBodyEdgeCases(t *testing.T) {
	gz := new(bytes.Buffer)
	zw := gzip.NewWriter(gz)
	_, _ = zw.Write([]byte("secret text"))
	_ = zw.Close()

	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string // value of the response attribute; empty: none
	}{
		{"empty body", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}, ""},
		{"whitespace body", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(" \n\t"))
		}, ""},
		{"many small writes", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)

			for _, p := range []string{"a", "b", "c"} {
				_, _ = w.Write([]byte(p))
			}
		}, "abc"},
		{"write header first", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("try later"))
		}, "try later"},
		{"gzip", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", "gzip")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write(gz.Bytes())
		}, ""},
		{"binary", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("looks like text"))
		}, ""},
		{"undeclared binary", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n\x00\x00"))
		}, ""},
		{"invalid utf-8", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("bad \xff byte"))
		}, "bad \uFFFD byte"},
		{"rune cut by the limit", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(strings.Repeat("x", maxLoggedBody-1) + "\u0142"))
		}, strings.Repeat("x", maxLoggedBody-1)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := serve5xx(t, tt.handler)
			if !strings.Contains(out, "level=ERROR") {
				t.Errorf("log %q is not at error level", out)
			}

			got, ok := responseAttr(out)
			if tt.want == "" {
				if ok {
					t.Errorf("log %q holds a response", out)
				}

				return
			}

			if got != tt.want {
				t.Errorf("response is %q, want %q (log %q)", got, tt.want, out)
			}
		})
	}
}
