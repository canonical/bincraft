// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package httprange

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/store"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

func TestIfRangeMatches(t *testing.T) {
	lastMod := time.Date(2026, 10, 12, 18, 43, 0, 0, time.UTC)
	lastModHTTP := lastMod.Format(http.TimeFormat)
	otherHTTP := lastMod.Add(time.Hour).Format(http.TimeFormat)

	cases := []struct {
		name         string
		ifRange      string
		etag         string
		lastModified time.Time
		want         bool
	}{
		{name: "absent", want: true},
		{name: "blank", ifRange: "  ", want: true},
		{name: "date equal", ifRange: lastModHTTP, lastModified: lastMod, want: true},
		{name: "date equal, sub-second Last-Modified", ifRange: lastModHTTP, lastModified: lastMod.Add(500 * time.Millisecond), want: true},
		{name: "date older than Last-Modified", ifRange: otherHTTP, lastModified: lastMod},
		{name: "date but no Last-Modified", ifRange: lastModHTTP},
		{name: "date unparseable", ifRange: "yesterday-ish", lastModified: lastMod},
		{name: "etag equal", ifRange: `"abc"`, etag: `"abc"`, want: true},
		{name: "etag differs", ifRange: `"abc"`, etag: `"def"`},
		{name: "etag but entity has none", ifRange: `"abc"`},
		{name: "weak etag from client never matches", ifRange: `W/"abc"`, etag: `W/"abc"`},
		{name: "weak etag on entity never matches", ifRange: `"abc"`, etag: `W/"abc"`},
		{name: "etag does not fall back to date", ifRange: `"abc"`, etag: `"def"`, lastModified: lastMod},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IfRangeMatches(c.ifRange, c.etag, c.lastModified); got != c.want {
				t.Errorf("IfRangeMatches(%q, %q, %v) = %v, want %v", c.ifRange, c.etag, c.lastModified, got, c.want)
			}
		})
	}
}

func TestRequested(t *testing.T) {
	lastMod := time.Date(2026, 10, 12, 18, 43, 0, 0, time.UTC)

	req := func(hdr map[string]string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "http://example.invalid/x", nil)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}

		return r
	}

	if _, ok := Requested(req(nil), "", lastMod); ok {
		t.Error("no Range header: want ok == false")
	}

	if rng, ok := Requested(req(map[string]string{"Range": "bytes=5-"}), "", lastMod); !ok || rng.Start != 5 || rng.End != -1 {
		t.Errorf("plain Range = %+v, %v", rng, ok)
	}

	match := map[string]string{"Range": "bytes=5-", "If-Range": lastMod.Format(http.TimeFormat)}
	if _, ok := Requested(req(match), "", lastMod); !ok {
		t.Error("Range + matching If-Range: want ok == true")
	}

	stale := map[string]string{"Range": "bytes=5-", "If-Range": lastMod.Add(-time.Hour).Format(http.TimeFormat)}
	if _, ok := Requested(req(stale), "", lastMod); ok {
		t.Error("Range + stale If-Range: want ok == false (serve the whole body)")
	}

	// If-Range without Range is meaningless and must not matter.
	if _, ok := Requested(req(map[string]string{"If-Range": "x"}), "", lastMod); ok {
		t.Error("If-Range alone: want ok == false")
	}
}

func TestParse(t *testing.T) {
	cases := []struct {
		header string
		want   Range
		wantOK bool
	}{
		{"bytes=0-", Range{0, -1}, true},
		{"bytes=5-9", Range{5, 9}, true},
		{"bytes=5-5", Range{5, 5}, true},
		{"", Range{}, false},
		{"items=0-5", Range{}, false},
		{"bytes=-500", Range{}, false}, // suffix ranges unsupported
		{"bytes=0-5,10-15", Range{}, false},
		{"bytes=9-5", Range{}, false},
		{"bytes=x-", Range{}, false},
		{"bytes=-", Range{}, false},
		{"bytes=5", Range{}, false},
		{"bytes=-1-5", Range{}, false},
	}

	for _, c := range cases {
		got, ok := Parse(c.header)
		if ok != c.wantOK || got != c.want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v, %v", c.header, got, ok, c.want, c.wantOK)
		}
	}
}

func TestBounds(t *testing.T) {
	cases := []struct {
		rng        Range
		size       int64
		start, end int64
		ok         bool
	}{
		{Range{0, -1}, 10, 0, 9, true},
		{Range{3, 5}, 10, 3, 5, true},
		{Range{3, 99}, 10, 3, 9, true}, // End clamped to the last byte
		{Range{9, -1}, 10, 9, 9, true},
		{Range{10, -1}, 10, 0, 0, false}, // starts at EOF
		{Range{0, -1}, 0, 0, 0, false},   // empty entity
	}

	for _, c := range cases {
		start, end, ok := c.rng.Bounds(c.size)
		if ok != c.ok || (ok && (start != c.start || end != c.end)) {
			t.Errorf("%+v.Bounds(%d) = %d, %d, %v; want %d, %d, %v", c.rng, c.size, start, end, ok, c.start, c.end, c.ok)
		}
	}
}

func putObject(t *testing.T, st store.Store, key, body string) {
	t.Helper()

	w, err := st.Create(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := io.WriteString(w, body); err != nil {
		t.Fatal(err)
	}

	if err := w.Commit(t.Context(), store.ObjectMeta{Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
}

func TestServeStored(t *testing.T) {
	const body = "0123456789abcdef"

	lastMod := time.Date(2026, 10, 12, 18, 55, 0, 0, time.UTC)
	st := memstore.New()
	putObject(t, st, "k", body)

	cases := []struct {
		name        string
		method      string
		hdr         map[string]string
		wantStatus  int
		wantBody    string
		wantContent string // Content-Range
		wantLength  string
	}{
		{"whole body", http.MethodGet, nil, 200, body, "", "16"},
		{"HEAD has no body", http.MethodHead, nil, 200, "", "", "16"},
		{"open-ended range", http.MethodGet, map[string]string{"Range": "bytes=10-"}, 206, body[10:], "bytes 10-15/16", "6"},
		{"bounded range", http.MethodGet, map[string]string{"Range": "bytes=2-4"}, 206, "234", "bytes 2-4/16", "3"},
		{"end clamped", http.MethodGet, map[string]string{"Range": "bytes=14-99"}, 206, "ef", "bytes 14-15/16", "2"},
		{"HEAD range has no body", http.MethodHead, map[string]string{"Range": "bytes=2-4"}, 206, "", "bytes 2-4/16", "3"},
		{"past the end", http.MethodGet, map[string]string{"Range": "bytes=16-"}, 416, "", "bytes */16", ""},
		{"If-Range matches", http.MethodGet, map[string]string{"Range": "bytes=10-", "If-Range": lastMod.Format(http.TimeFormat)}, 206, body[10:], "bytes 10-15/16", "6"},
		{"If-Range stale restarts", http.MethodGet, map[string]string{"Range": "bytes=10-", "If-Range": lastMod.Add(-time.Hour).Format(http.TimeFormat)}, 200, body, "", "16"},
		{"If-Range stale beats unsatisfiable range", http.MethodGet, map[string]string{"Range": "bytes=99-", "If-Range": "garbage"}, 200, body, "", "16"},
		{"unsupported range form is ignored", http.MethodGet, map[string]string{"Range": "bytes=-3"}, 200, body, "", "16"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(c.method, "http://example.invalid/x", nil)
			for k, v := range c.hdr {
				r.Header.Set(k, v)
			}

			w := httptest.NewRecorder()
			ServeStored(w, r, st, "k", int64(len(body)), "", lastMod)

			if w.Code != c.wantStatus || w.Body.String() != c.wantBody {
				t.Fatalf("status = %d, body = %q; want %d, %q", w.Code, w.Body.String(), c.wantStatus, c.wantBody)
			}

			if got := w.Header().Get("Content-Range"); got != c.wantContent {
				t.Errorf("Content-Range = %q, want %q", got, c.wantContent)
			}

			if got := w.Header().Get("Content-Length"); got != c.wantLength {
				t.Errorf("Content-Length = %q, want %q", got, c.wantLength)
			}

			if got := BodyLength(r, int64(len(body)), "", lastMod); got != int64(w.Body.Len()) {
				t.Errorf("BodyLength = %d, but Serve sent %d bytes", got, w.Body.Len())
			}
		})
	}
}

func TestServeStored_MissingObject(t *testing.T) {
	for _, rangeHdr := range []string{"", "bytes=0-"} {
		r := httptest.NewRequest(http.MethodGet, "http://example.invalid/x", nil)
		if rangeHdr != "" {
			r.Header.Set("Range", rangeHdr)
		}

		w := httptest.NewRecorder()
		ServeStored(w, r, memstore.New(), "absent", 10, "", time.Time{})

		if w.Code != http.StatusInternalServerError {
			t.Errorf("Range %q: status = %d, want 500", rangeHdr, w.Code)
		}
	}
}

func TestNotModified(t *testing.T) {
	lastMod := time.Date(2026, 10, 12, 18, 43, 0, 0, time.UTC)
	at := func(d time.Duration) string { return lastMod.Add(d).Format(http.TimeFormat) }
	future := time.Now().Add(24 * time.Hour).UTC().Format(http.TimeFormat)

	cases := []struct {
		name         string
		method       string
		hdr          map[string]string
		etag         string
		lastModified time.Time
		want         bool
	}{
		{name: "no preconditions"},
		{name: "IMS equal", hdr: map[string]string{"If-Modified-Since": at(0)}, lastModified: lastMod, want: true},
		{name: "IMS newer than entity", hdr: map[string]string{"If-Modified-Since": at(time.Hour)}, lastModified: lastMod, want: true},
		{name: "IMS older than entity", hdr: map[string]string{"If-Modified-Since": at(-time.Second)}, lastModified: lastMod},
		{name: "IMS, sub-second Last-Modified", hdr: map[string]string{"If-Modified-Since": at(0)}, lastModified: lastMod.Add(900 * time.Millisecond), want: true},
		{name: "IMS but entity has no Last-Modified", hdr: map[string]string{"If-Modified-Since": at(0)}},
		{name: "IMS unparseable", hdr: map[string]string{"If-Modified-Since": "recently"}, lastModified: lastMod},
		{name: "IMS in the future is ignored", hdr: map[string]string{"If-Modified-Since": future}, lastModified: lastMod},
		{name: "INM equal", hdr: map[string]string{"If-None-Match": `"abc"`}, etag: `"abc"`, want: true},
		{name: "INM differs", hdr: map[string]string{"If-None-Match": `"abc"`}, etag: `"def"`},
		{name: "INM list contains it", hdr: map[string]string{"If-None-Match": `"x", "abc" ,"y"`}, etag: `"abc"`, want: true},
		{name: "INM weak comparison, client side", hdr: map[string]string{"If-None-Match": `W/"abc"`}, etag: `"abc"`, want: true},
		{name: "INM weak comparison, entity side", hdr: map[string]string{"If-None-Match": `"abc"`}, etag: `W/"abc"`, want: true},
		{name: "INM star", hdr: map[string]string{"If-None-Match": "*"}, etag: `"abc"`, want: true},
		{name: "INM but entity has no tag", hdr: map[string]string{"If-None-Match": `"abc"`}},
		{name: "INM wins over a matching IMS", hdr: map[string]string{"If-None-Match": `"abc"`, "If-Modified-Since": at(time.Hour)}, etag: `"def"`, lastModified: lastMod},
		{name: "INM matching wins over a stale IMS", hdr: map[string]string{"If-None-Match": `"abc"`, "If-Modified-Since": at(-time.Hour)}, etag: `"abc"`, lastModified: lastMod, want: true},
		{name: "POST is never 304", method: http.MethodPost, hdr: map[string]string{"If-Modified-Since": at(0)}, lastModified: lastMod},
		{name: "HEAD is", method: http.MethodHead, hdr: map[string]string{"If-Modified-Since": at(0)}, lastModified: lastMod, want: true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			method := c.method
			if method == "" {
				method = http.MethodGet
			}

			r := httptest.NewRequest(method, "http://example.invalid/x", nil)
			for k, v := range c.hdr {
				r.Header.Set(k, v)
			}

			if got := NotModified(r, c.etag, c.lastModified); got != c.want {
				t.Errorf("NotModified = %v, want %v", got, c.want)
			}
		})
	}
}

func TestServeStored_NotModified(t *testing.T) {
	const body = "0123456789abcdef"

	lastMod := time.Date(2026, 10, 12, 18, 55, 0, 0, time.UTC)
	st := memstore.New()
	putObject(t, st, "k", body)

	do := func(hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://example.invalid/x", nil)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}

		w := httptest.NewRecorder()
		w.Header().Set("ETag", `"v1"`) // the caller's headers; a 304 must keep them
		ServeStored(w, r, st, "k", int64(len(body)), `"v1"`, lastMod)

		if got := BodyLength(r, int64(len(body)), `"v1"`, lastMod); got != int64(w.Body.Len()) {
			t.Errorf("%v: BodyLength = %d, but Serve sent %d bytes", hdr, got, w.Body.Len())
		}

		return w
	}

	w := do(map[string]string{"If-Modified-Since": lastMod.Format(http.TimeFormat)})
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "" {
		t.Errorf("IMS hit: status=%d body=%q Content-Length=%q; want an empty 304", w.Code, w.Body.String(), w.Header().Get("Content-Length"))
	}

	if w.Header().Get("ETag") != `"v1"` {
		t.Errorf("304 lost the caller's ETag header")
	}

	// A satisfied precondition outranks Range: the client is current.
	w = do(map[string]string{"If-None-Match": `"v1"`, "Range": "bytes=4-"})
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("INM + Range: status=%d body=%q, want an empty 304", w.Code, w.Body.String())
	}

	// A failed precondition falls through to the ordinary paths.
	w = do(map[string]string{"If-None-Match": `"v0"`})
	if w.Code != http.StatusOK || w.Body.String() != body {
		t.Errorf("INM miss: status=%d body=%q, want 200 + body", w.Code, w.Body.String())
	}

	w = do(map[string]string{"If-Modified-Since": lastMod.Add(-time.Hour).Format(http.TimeFormat), "Range": "bytes=10-"})
	if w.Code != http.StatusPartialContent || w.Body.String() != body[10:] {
		t.Errorf("stale IMS + Range: status=%d body=%q, want 206 tail", w.Code, w.Body.String())
	}
}

func TestServeBytes(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Range", "bytes=6-")

	rec := httptest.NewRecorder()
	ServeBytes(rec, req, []byte("hello world"), "text/plain")

	if rec.Code != http.StatusPartialContent || rec.Body.String() != "world" {
		t.Errorf("status %d body %q, want 206 %q", rec.Code, rec.Body.String(), "world")
	}

	if got := rec.Header().Get("Content-Type"); got != "text/plain" {
		t.Errorf("Content-Type = %q, want text/plain", got)
	}
}

// flushLog is a ResponseWriter that records body writes and flushes in
// the order they happen.
type flushLog struct {
	*httptest.ResponseRecorder
	events []string
}

func (fl *flushLog) Write(p []byte) (int, error) {
	fl.events = append(fl.events, string(p))
	return fl.ResponseRecorder.Write(p)
}

func (fl *flushLog) Flush() {
	fl.events = append(fl.events, "flush")
	fl.ResponseRecorder.Flush()
}

// chunks reads as each of its elements in turn, one per Read.
type chunks []string

func (c *chunks) Read(p []byte) (int, error) {
	if len(*c) == 0 {
		return 0, io.EOF
	}

	n := copy(p, (*c)[0])
	*c = (*c)[1:]

	return n, nil
}

// TestServe_FlushHeadersFlushesEachChunk: an entity that is still being
// produced reaches the client chunk by chunk, not once the server's write
// buffer fills.
func TestServe_FlushHeadersFlushesEachChunk(t *testing.T) {
	rec := &flushLog{ResponseRecorder: httptest.NewRecorder()}

	Serve(rec, httptest.NewRequest(http.MethodGet, "/", nil), Entity{
		Size: 4,
		Open: func(int64, int64) (io.ReadCloser, error) {
			return io.NopCloser(&chunks{"ab", "cd"}), nil
		},
		FlushHeaders: true,
	})

	want := []string{"flush", "ab", "flush", "cd", "flush"}
	if !slices.Equal(rec.events, want) {
		t.Errorf("events = %q, want %q", rec.events, want)
	}
}
