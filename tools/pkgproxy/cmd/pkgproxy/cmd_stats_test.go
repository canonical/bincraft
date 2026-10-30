// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
)

func TestFormatBytes(t *testing.T) {
	tests := []struct {
		n    int64
		want string
	}{
		{0, "0 B"},
		{1, "1 B"},
		{1023, "1023 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{1024 * 1024, "1.0 MB"},
		{1024 * 1024 * 1024, "1.0 GB"},
		{20 * 1024 * 1024 * 1024, "20.0 GB"},
	}

	for _, tt := range tests {
		if got := formatBytes(tt.n); got != tt.want {
			t.Errorf("formatBytes(%d) = %q, want %q", tt.n, got, tt.want)
		}
	}
}

func TestRenderReport_ContainsExpectedFigures(t *testing.T) {
	entries := []stats.Entry{
		{Type: stats.TypeSnap, Key: "hello-world", Content: true, Hits: 3, Fetches: 5, BytesSaved: 3 * 20480},
		{Type: stats.TypeApt, Key: "deb.debian.org/pool/main/h/hello/hello_2.10-3_amd64.deb", Content: true, SizeBytes: 1000, Hits: 4, Fetches: 1, BytesSaved: 4000},
		{Type: stats.TypeGoMod, Key: "golang.org/x/mod/@v/v0.35.0.zip", Content: true, SizeBytes: 2000, Hits: 2, Fetches: 1, BytesSaved: 4000},
		{Type: stats.TypeLxd, Key: "pkgproxy-ubuntu/streams/v1/index.json", SizeBytes: 500, Hits: 6, Fetches: 1, BytesSaved: 3000},
		{Type: stats.TypeDocker, Key: "library/debian@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Content: true, SizeBytes: 100, Hits: 7, Fetches: 1, BytesSaved: 700},
	}

	var buf bytes.Buffer

	renderReport(context.Background(), &buf, entries, 20, nil, nil)

	out := buf.String()

	for _, want := range []string{
		"hello-world",
		"hello_2.10-3_amd64.deb", // basename, not the full archiveID/pool/... key
		"golang.org/x/mod/@v/v0.35.0.zip",
		"pkgproxy-ubuntu/streams/v1/index.json",
		"library/debian@sha256:0123456789ab ", // digest shortened like docker's own CLI
		"Docker images: 700 B",
		"Total bandwidth saved: 68.5 KB  (snaps: 60.0 KB, apt: 3.9 KB, go modules: 3.9 KB, LXD images: 0 B,",
		"Metadata served from the cache, not counted as saved: 2.9 KB",
		"(2.9 KB)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q; got:\n%s", want, out)
		}
	}

	// The full key (with the archive-host prefix) must not leak into the
	// human report — only the basename belongs in the PACKAGE column.
	if strings.Contains(out, "deb.debian.org/pool") {
		t.Errorf("output should show only the deb basename, not the full key; got:\n%s", out)
	}
}

func TestRenderReport_SinceHeaderNotesEffectiveWindow(t *testing.T) {
	var buf bytes.Buffer

	now := time.Now()
	since := &sinceHeader{Requested: now.Add(-time.Hour), Actual: now.Add(-time.Hour)}

	renderReport(context.Background(), &buf, nil, 20, since, nil)

	out := buf.String()
	if !strings.Contains(out, "Showing changes since") {
		t.Errorf("output missing the since header; got:\n%s", out)
	}

	if strings.Contains(out, "history only reaches back") {
		t.Errorf("clamp note should not appear when Actual == Requested; got:\n%s", out)
	}
}

func TestRenderReport_SinceHeaderNotesClamp(t *testing.T) {
	var buf bytes.Buffer

	now := time.Now()
	since := &sinceHeader{Requested: now.Add(-999 * time.Hour), Actual: now.Add(-time.Hour)}

	renderReport(context.Background(), &buf, nil, 20, since, nil)

	if out := buf.String(); !strings.Contains(out, "history only reaches back") {
		t.Errorf("output missing the clamp note when Actual is well after Requested; got:\n%s", out)
	}
}

func TestParseSinceFlag(t *testing.T) {
	now := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		raw  string
		want time.Time
	}{
		{"1700000000", time.Unix(1700000000, 0)},
		{"2026-08-24T10:00:00Z", time.Date(2026, 8, 24, 10, 0, 0, 0, time.UTC)},
		{"30m", now.Add(-30 * time.Minute)},
		{"2h", now.Add(-2 * time.Hour)},
	}

	for _, tt := range tests {
		got, err := parseSinceFlag(tt.raw, now)
		if err != nil {
			t.Errorf("parseSinceFlag(%q) error = %v", tt.raw, err)

			continue
		}

		if !got.Equal(tt.want) {
			t.Errorf("parseSinceFlag(%q) = %v, want %v", tt.raw, got, tt.want)
		}
	}
}

func TestParseSinceFlag_InvalidIsError(t *testing.T) {
	if _, err := parseSinceFlag("not-a-time", time.Now()); err == nil {
		t.Error("parseSinceFlag(\"not-a-time\") error = nil, want an error")
	}
}

func TestRenderReport_EmptyShowsPlaceholder(t *testing.T) {
	var buf bytes.Buffer

	renderReport(context.Background(), &buf, nil, 20, nil, nil)

	out := buf.String()
	if strings.Count(out, "(no cache hits yet") != 1 {
		t.Errorf("expected the empty table to show a placeholder; got:\n%s", out)
	}
}

// unixServer starts srv listening on a fresh UNIX socket under t.TempDir()
// and returns its path, shutting the server down on test cleanup.
func unixServer(t *testing.T, handler http.Handler) string {
	t.Helper()

	sockPath := filepath.Join(t.TempDir(), "stats.sock")

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("net.Listen(unix): %v", err)
	}

	srv := &http.Server{Handler: handler, ReadHeaderTimeout: time.Second}

	go func() { _ = srv.Serve(ln) }()

	t.Cleanup(func() { _ = srv.Close() })

	return sockPath
}

func TestCtlClient_GetJSON_RoundTrips(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pkgproxy/v1/stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"type":"snap","key":"hello-world","hits":1,"fetches":2,"bytes-saved":20480}]`))
	})

	sockPath := unixServer(t, mux)
	client := &ctlClient{socketPath: sockPath}

	var got []stats.Entry
	if err := client.getJSON(context.Background(), "/pkgproxy/v1/stats", &got); err != nil {
		t.Fatalf("getJSON() error = %v", err)
	}

	if len(got) != 1 || got[0].Key != "hello-world" {
		t.Errorf("got %+v", got)
	}
}

func TestCtlClient_GetJSON_NonOKStatusIsError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pkgproxy/v1/stats", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})

	sockPath := unixServer(t, mux)
	client := &ctlClient{socketPath: sockPath}

	var got json.RawMessage
	if err := client.getJSON(context.Background(), "/pkgproxy/v1/stats", &got); err == nil {
		t.Fatal("getJSON() error = nil, want an error for HTTP 500")
	}
}

func TestCtlClient_GetJSON_MissingSocketIsError(t *testing.T) {
	client := &ctlClient{socketPath: filepath.Join(t.TempDir(), "does-not-exist.sock")}

	var got json.RawMessage
	if err := client.getJSON(context.Background(), "/pkgproxy/v1/stats", &got); err == nil {
		t.Fatal("getJSON() error = nil, want an error for a missing socket")
	}
}

// statsDaemon serves canned /pkgproxy/v1/stats responses on a stats socket in the
// default location, and info at /pkgproxy/v1/info unless it is empty (as for a
// daemon whose /pkgproxy/v1/info cannot be read), and returns a function reporting
// the query string of the last /pkgproxy/v1/stats request.
func statsDaemon(t *testing.T, info string) func() string {
	t.Helper()

	var (
		mu    sync.Mutex
		query string
	)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /pkgproxy/v1/stats", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		query = r.URL.RawQuery
		mu.Unlock()

		entries := []stats.Entry{
			{Type: stats.TypeApt, Key: "deb.debian.org/pool/main/h/hello/hello_2.10-3_amd64.deb", Content: true, SizeBytes: 53760, Hits: 4, Fetches: 1, BytesSaved: 215040},
			{Type: stats.TypeGoMod, Key: "golang.org/x/mod/@v/v0.35.0.zip", Content: true, SizeBytes: 2048, Hits: 2, Fetches: 1, BytesSaved: 4096},
			{Type: stats.TypeApt, Key: "deb.debian.org/debian/dists/bookworm/InRelease", SizeBytes: 1024, Hits: 3, Fetches: 2, BytesSaved: 3072},
		}

		if r.URL.Query().Has("since") {
			_ = json.NewEncoder(w).Encode(statsapi.SinceReport{Since: time.Unix(1700000000, 0).UTC(), Entries: entries[1:]})

			return
		}

		_ = json.NewEncoder(w).Encode(entries)
	})

	if info != "" {
		mux.HandleFunc("GET "+statsapi.InfoPath, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(info))
		})
	}

	sockPath := unixServer(t, mux)
	t.Setenv(snapCommonEnvVar, filepath.Dir(sockPath))

	return func() string {
		mu.Lock()
		defer mu.Unlock()

		return query
	}
}

func TestCtlStats_Help(t *testing.T) {
	inv := invoke(t, ctlName, statsSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl stats [OPTIONS]

Show what is in the cache and how much downloading it saved, for every
kind of download together.

Available options:
  -json
    <TAB>print JSON instead of a report
  -limit int
    <TAB>show at most this many entries, those that saved the most (default 20)
  -r string
    <TAB>show only changes since this time: a Unix timestamp, an RFC3339 time, or how long ago, such as 30m or 2h
  -socket-path string
    <TAB>pkgproxy's stats socket (default: $SNAP_COMMON/stats.sock in the snap, otherwise /run/pkgproxy/stats.sock)
`))
}

func TestCtlStats(t *testing.T) {
	query := statsDaemon(t, "")

	inv := invoke(t, ctlName, statsSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
pkgproxy cache usage
====================

`+ctlStatsTable),
		inv.ExpectStderr(""))

	if query() != "limit=20" {
		t.Errorf("query = %q", query())
	}
}

func TestCtlStats_JSON(t *testing.T) {
	query := statsDaemon(t, "")

	inv := invoke(t, ctlName, statsSubcommandName, "-json", "-limit", "5")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
[
  {
    "type": "apt",
    "key": "deb.debian.org/pool/main/h/hello/hello_2.10-3_amd64.deb",
    "content": true,
    "size-bytes": 53760,
    "hits": 4,
    "fetches": 1,
    "bytes-saved": 215040
  },
  {
    "type": "gomod",
    "key": "golang.org/x/mod/@v/v0.35.0.zip",
    "content": true,
    "size-bytes": 2048,
    "hits": 2,
    "fetches": 1,
    "bytes-saved": 4096
  },
  {
    "type": "apt",
    "key": "deb.debian.org/debian/dists/bookworm/InRelease",
    "content": false,
    "size-bytes": 1024,
    "hits": 3,
    "fetches": 2,
    "bytes-saved": 3072
  }
]
`),
		inv.ExpectStderr(""))

	if query() != "limit=5" {
		t.Errorf("query = %q", query())
	}
}

func TestCtlStats_Since(t *testing.T) {
	query := statsDaemon(t, "")

	inv := invoke(t, ctlName, statsSubcommandName, "-r", "1700000000")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
pkgproxy cache usage
====================

Showing changes since <WILDCARD since:\S+> (<WILDCARD ago:\S+> ago)

Total bandwidth saved: 4.0 KB  (snaps: 0 B, apt: 0 B, go modules: 4.0 KB, LXD images: 0 B, Docker images: 0 B)
Metadata served from the cache, not counted as saved: 3.0 KB  (in parentheses below)

CACHE ENTRIES (top 20 by bytes saved)
TYPE   KEY                              SIZE    HITS  FETCHES  SAVED
gomod  golang.org/x/mod/@v/v0.35.0.zip  2.0 KB  2     1        4.0 KB
apt    InRelease                        1.0 KB  3     2        (3.0 KB)
TOTAL                                           5     3        4.0 KB
`),
		inv.ExpectStderr(""))

	if query() != "limit=20&since=1700000000" {
		t.Errorf("query = %q", query())
	}
}

func TestCtlStats_BadSince(t *testing.T) {
	inv := invoke(t, ctlName, statsSubcommandName, "-r", "bogus")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderr("pkgproxyctl error: cannot use -r \"bogus\": not a Unix timestamp, RFC3339 timestamp, or duration\n"))
}

func TestCtlStats_NoDaemon(t *testing.T) {
	dir := noDaemon(t)

	t.Setenv(snapInstanceNameEnvVar, "")

	inv := invoke(t, ctlName, statsSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrTemplate(`pkgproxyctl error: cannot show the statistics: pkgproxy is not running: cannot reach pkgproxy's stats socket (<VARIABLE dir>/stats.sock): <WILDCARD .*>connect: no such file or directory
`, map[string]string{"dir": dir}))

	t.Setenv(snapInstanceNameEnvVar, "pkgproxy")

	inv = invoke(t, ctlName, statsSubcommandName, "-r", "1h")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrTemplate(`pkgproxyctl error: cannot show the statistics: pkgproxy is not running. Start it with "sudo snap start pkgproxy" and see why it stopped with "snap logs pkgproxy": cannot reach pkgproxy's stats socket (<VARIABLE dir>/stats.sock): <WILDCARD .*>connect: no such file or directory
`, map[string]string{"dir": dir}))
}

// TestCtlStats_SocketError checks that a stats socket that answers with an
// error is not mistaken for pkgproxy not running.
func TestCtlStats_SocketError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pkgproxy/v1/stats", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})

	t.Setenv(snapCommonEnvVar, filepath.Dir(unixServer(t, mux)))

	inv := invoke(t, ctlName, statsSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderr("pkgproxyctl error: cannot use pkgproxy's stats socket: /pkgproxy/v1/stats?limit=20 answered HTTP 500\n"))
}

func TestCtlStats_RejectsArguments(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, statsSubcommandName, "apt")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("Usage: pkgproxyctl stats [OPTIONS]\n"),
		inv.ExpectStderrFragment("\npkgproxyctl error: cannot run pkgproxyctl stats: unexpected arguments: \"apt\"\n"))
}

// ctlStatsTable is the part of TestCtlStats's report statsDaemon's
// entries make, from the total on.
const ctlStatsTable = `Total bandwidth saved: 214.0 KB  (snaps: 0 B, apt: 210.0 KB, go modules: 4.0 KB, LXD images: 0 B, Docker images: 0 B)
Metadata served from the cache, not counted as saved: 3.0 KB  (in parentheses below)

CACHE ENTRIES (top 20 by bytes saved)
TYPE   KEY                              SIZE     HITS  FETCHES  SAVED
apt    hello_2.10-3_amd64.deb           52.5 KB  4     1        210.0 KB
gomod  golang.org/x/mod/@v/v0.35.0.zip  2.0 KB   2     1        4.0 KB
apt    InRelease                        1.0 KB   3     2        (3.0 KB)
TOTAL                                            9     4        214.0 KB
`

// TestCtlStats_Offline checks that the report shows the offline mode, and
// each upstream pkgproxy is leaving alone, when the mode is not "never".
func TestCtlStats_Offline(t *testing.T) {
	statsDaemon(t, `{"addr":":3142","lxd_tls_addr":":3143","setup_page":true,"offline":{"mode":"store-overloaded","upstreams":[{"host":"api.snapcraft.io","state":"open","retry_in_seconds":42},{"host":"deb.debian.org","state":"half-open"}]}}`)

	inv := invoke(t, ctlName, statsSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
pkgproxy cache usage
====================

offline mode: "store-overloaded"
upstream api.snapcraft.io: open, next probe in 42 s
upstream deb.debian.org: half-open

`+ctlStatsTable),
		inv.ExpectStderr(""))
}

// TestCtlStats_OfflineAutomatic checks that the report says why pkgproxy
// is offline by itself (-auto-offline).
func TestCtlStats_OfflineAutomatic(t *testing.T) {
	statsDaemon(t, `{"addr":":3142","lxd_tls_addr":":3143","setup_page":true,"offline":{"mode":"offline","automatic":"no-network","configured_mode":"never","upstreams":[]}}`)

	inv := invoke(t, ctlName, statsSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
pkgproxy cache usage
====================

offline mode: "offline"
offline automatically, because this machine has no network; the mode "never" applies again when it is back

`+ctlStatsTable),
		inv.ExpectStderr(""))
}

// TestCtlStats_OfflineNever checks that the mode "never", the default, is
// not shown, and that -json prints only the stats, whatever /pkgproxy/v1/info says.
func TestCtlStats_OfflineNever(t *testing.T) {
	statsDaemon(t, `{"addr":":3142","lxd_tls_addr":":3143","setup_page":true,"offline":{"mode":"never","upstreams":[]}}`)

	inv := invoke(t, ctlName, statsSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
pkgproxy cache usage
====================

`+ctlStatsTable),
		inv.ExpectStderr(""))
}

// TestCtlStats_JSONLeavesOfflineOut checks that -json prints the stats
// alone, as before, whatever /pkgproxy/v1/info says.
func TestCtlStats_JSONLeavesOfflineOut(t *testing.T) {
	statsDaemon(t, `{"addr":":3142","offline":{"mode":"offline","upstreams":[]}}`)

	inv := invoke(t, ctlName, statsSubcommandName, "-json")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdoutFragment(`"bytes-saved": 4096`),
		inv.ExpectStderr(""))

	if out := inv.Stdout.String(); !strings.HasPrefix(out, "[\n") || strings.Contains(out, "offline") {
		t.Errorf("stdout is not the bare stats array:\n%s", out)
	}
}
