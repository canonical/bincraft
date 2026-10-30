// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
)

// noHitsYetMsg is what the table renderer prints in place of an empty
// table. The stats API only reports entries with at least one cache hit,
// so an empty table doesn't mean an empty cache: content fetched only once
// is cached but has saved nothing yet.
const noHitsYetMsg = "  (no cache hits yet: an entry shows up here once something is downloaded a second time)"

// defaultCtlLimit is smaller than statsapi's own default
// (statsapi.defaultStatsLimit, 200): that default sizes a JSON API
// response, this one sizes a table a human is meant to actually read in a
// terminal.
const defaultCtlLimit = 20

// statsTableRowFmt and statsTableTotalFmt are the unified stats table's
// row and total-row formats: TYPE / KEY / SIZE / HITS / FETCHES / SAVED.
const (
	statsTableRowFmt   = "%s\t%s\t%s\t%d\t%d\t%s\n"
	statsTableTotalFmt = "TOTAL\t\t\t%d\t%d\t%s\n"
)

// ctlStatsCmd implements "pkgproxyctl stats": fetch the unified stats API
// endpoint from a running daemon and render it for a human deciding
// whether the cache is earning its keep.
type ctlStatsCmd struct {
	socketPath string
	limit      int
	jsonOutput bool
	since      string
}

func (cmd *ctlStatsCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "show what is cached and how much downloading it saved")
}

func (cmd *ctlStatsCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	fl.StringVar(&cmd.socketPath, flagNameSocketPath, "", l10n.D.Tr(ctx, statsSocketPathUsage))
	fl.IntVar(&cmd.limit, "limit", defaultCtlLimit, l10n.D.Tr(ctx, "show at most this many entries, those that saved the most"))
	fl.BoolVar(&cmd.jsonOutput, "json", false, l10n.D.Tr(ctx, "print JSON instead of a report"))
	fl.StringVar(&cmd.since, "r", "", l10n.D.Tr(ctx, "show only changes since this time: a Unix timestamp, an RFC3339 time, or how long ago, such as 30m or 2h"))

	return fl
}

func (cmd *ctlStatsCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printUsage(ctx, fl, usageNoArgs(ctx, fl), describe(l10n.D.Tr(ctx, "Show what is in the cache and how much downloading it saved, for every kind of download together.")))
}

func (cmd *ctlStatsCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	if cmd.socketPath == "" {
		cmd.socketPath = defaultStatsSocketPath()
	}

	client := &ctlClient{socketPath: cmd.socketPath}

	var sinceParam string

	var requestedSince time.Time

	if cmd.since != "" {
		t, err := parseSinceFlag(cmd.since, time.Now())
		if err != nil {
			return l10n.D.Errorf("cannot use -r %q: %w", cmd.since, err)
		}

		requestedSince = t
		sinceParam = fmt.Sprintf("since=%d", t.Unix())
	}

	var (
		entries     []stats.Entry
		actualSince time.Time
	)

	if cmd.since == "" {
		if err := client.getJSON(ctx, fmt.Sprintf("%s?limit=%d", statsapi.StatsPath, cmd.limit), &entries); err != nil {
			return statsError(err)
		}
	} else {
		var report statsapi.SinceReport
		if err := client.getJSON(ctx, fmt.Sprintf("%s?limit=%d&%s", statsapi.StatsPath, cmd.limit, sinceParam), &report); err != nil {
			return statsError(err)
		}

		entries = report.Entries
		actualSince = report.Since
	}

	_, stdout, _ := cmdr.Stdio(ctx)

	if cmd.jsonOutput {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")

		if cmd.since == "" {
			return enc.Encode(entries)
		}

		return enc.Encode(struct {
			Since   time.Time     `json:"since"`
			Entries []stats.Entry `json:"entries"`
		}{actualSince, entries})
	}

	var since *sinceHeader
	if cmd.since != "" {
		since = &sinceHeader{Requested: requestedSince, Actual: actualSince}
	}

	// The offline state is extra: a daemon from before 0.9.0 has none,
	// and a failure to read it leaves the report as it was.
	var info statsapi.Info

	_ = client.getJSON(ctx, statsapi.InfoPath, &info)

	renderReport(ctx, stdout, entries, cmd.limit, since, info.Offline)

	return nil
}

// sinceHeader carries -r's requested and (server-clamped) actual window
// start into renderReport, so it can note when the daemon couldn't honor
// the full requested window (see statsapi.parseSince/stats.Recorder's
// TopSinceByBytesSaved).
type sinceHeader struct {
	Requested time.Time
	Actual    time.Time
}

// parseSinceFlag interprets -r's value: a Unix timestamp (seconds), an
// RFC3339 timestamp, or a duration meaning "ago" relative to now (e.g.
// "30m" for "30 minutes ago") — whichever parses first, in that order.
func parseSinceFlag(raw string, now time.Time) (time.Time, error) {
	if sec, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Unix(sec, 0), nil
	}

	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}

	if d, err := time.ParseDuration(raw); err == nil {
		return now.Add(-d), nil
	}

	return time.Time{}, l10n.D.Errorf("not a Unix timestamp, RFC3339 timestamp, or duration")
}

func (cmd *ctlStatsCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// renderReport writes a human-readable cache-usage report to w: an
// overall bandwidth-saved summary (broken down by type), which adds up
// only the entries that are content (stats.Entry.Content), and the
// metadata served besides, followed by a
// single table of the top limit entries across every proxy (apt, snap,
// go modules, LXD images, Docker images), ranked by bytes saved. A non-nil since prints
// a header noting the windowed report's effective start time (and a note
// if the daemon clamped it further back than requested — see
// sinceHeader) instead of the default all-time title. A non-nil offline
// whose mode is not "never" prints the mode, and the upstreams pkgproxy is
// leaving alone, under the title.
func renderReport(ctx context.Context, w io.Writer, entries []stats.Entry, limit int, since *sinceHeader, offlineState *offline.State) {
	var totalBytesSaved, totalMetadata, totalHits, totalFetches int64

	byType := make(map[string]int64, 5)

	for _, e := range entries {
		totalHits += e.Hits
		totalFetches += e.Fetches

		if !e.Content {
			totalMetadata += e.BytesSaved

			continue
		}

		totalBytesSaved += e.BytesSaved
		byType[e.Type] += e.BytesSaved
	}

	header := l10n.D.Tr(ctx, "pkgproxy cache usage")
	_, _ = fmt.Fprintf(w, "%s\n", header)
	_, _ = fmt.Fprintf(w, "%s\n\n", strings.Repeat("=", utf8.RuneCountInString(header)))

	if offlineState != nil && offlineState.Mode != offline.ModeNever.String() {
		printOfflineState(ctx, w, offlineState.Mode, offlineState.Upstreams)
		printOfflineAutomatic(ctx, w, offlineState.Automatic, offlineState.ConfiguredMode)
		_, _ = fmt.Fprintln(w)
	}

	if since != nil {
		_, _ = fmt.Fprintf(w, l10n.D.Tr(ctx, "Showing changes since %s (%s ago)\n"),
			since.Actual.Local().Format(time.RFC3339), time.Since(since.Actual).Round(time.Second))

		if since.Actual.After(since.Requested.Add(time.Second)) {
			_, _ = fmt.Fprintf(w, l10n.D.Tr(ctx, "(history only reaches back this far — your requested %s was older)\n"),
				since.Requested.Local().Format(time.RFC3339))
		}

		_, _ = fmt.Fprintln(w)
	}

	_, _ = fmt.Fprintf(w, l10n.D.Tr(ctx, "Total bandwidth saved: %s  (snaps: %s, apt: %s, go modules: %s, LXD images: %s, Docker images: %s)\n"),
		formatBytes(totalBytesSaved), formatBytes(byType[stats.TypeSnap]), formatBytes(byType[stats.TypeApt]), formatBytes(byType[stats.TypeGoMod]), formatBytes(byType[stats.TypeLxd]), formatBytes(byType[stats.TypeDocker]))

	if totalMetadata > 0 {
		// TRANSLATORS: %s is a size. Metadata is the indexes that say
		// what packages, modules and images there are. The SAVED column
		// shows it in parentheses.
		_, _ = fmt.Fprintf(w, l10n.D.Tr(ctx, "Metadata served from the cache, not counted as saved: %s  (in parentheses below)\n"), formatBytes(totalMetadata))
	}

	_, _ = fmt.Fprintln(w)

	renderStatsTable(ctx, w, entries, limit, totalHits, totalFetches, totalBytesSaved)
}

// renderStatsTable renders entries as a single table with columns TYPE,
// KEY, SIZE, HITS, FETCHES, and SAVED — see stats.Entry's doc comment for
// how snap rollups (SizeBytes=the most-recently-active revision's size,
// Fetches=rolled-up download count) fit into these per-object-shaped
// columns. A metadata entry's SAVED is in parentheses, as the total,
// totalBytesSaved, leaves it out.
func renderStatsTable(ctx context.Context, w io.Writer, entries []stats.Entry, limit int, totalHits, totalFetches, totalBytesSaved int64) {
	_, _ = fmt.Fprintf(w, l10n.D.Tr(ctx, "CACHE ENTRIES (top %d by bytes saved)\n"), limit)

	if len(entries) == 0 {
		_, _ = fmt.Fprintln(w, l10n.D.Tr(ctx, noHitsYetMsg))
		return
	}

	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	defer func() { _ = tw.Flush() }()

	_, _ = fmt.Fprintln(tw, l10n.D.Tr(ctx, "TYPE\tKEY\tSIZE\tHITS\tFETCHES\tSAVED"))

	for _, e := range entries {
		saved := formatBytes(e.BytesSaved)
		if !e.Content {
			saved = "(" + saved + ")"
		}

		_, _ = fmt.Fprintf(tw, statsTableRowFmt, e.Type, entryKeyLabel(ctx, e), formatBytes(e.SizeBytes), e.Hits, e.Fetches, saved)
	}

	_, _ = fmt.Fprintf(tw, l10n.D.Tr(ctx, statsTableTotalFmt), totalHits, totalFetches, formatBytes(totalBytesSaved))
}

// entryKeyLabel renders e's KEY column: apt entries show only the
// pool/**-relative basename (not the full archive-host-prefixed key —
// see TestRenderReport_ContainsExpectedFigures), snap entries show the
// snap name or a placeholder for the "" unassociated-blob bucket (see
// stats.Entry's doc comment), docker entries shorten their
// "<repository>@sha256:<hex>" digest to the 12-hex-digit form docker's
// own CLI shows, and every other type shows its key as-is.
func entryKeyLabel(ctx context.Context, e stats.Entry) string {
	switch e.Type {
	case stats.TypeApt:
		return path.Base(e.Key)
	case stats.TypeDocker:
		return shortDigestKey(e.Key)
	case stats.TypeSnap:
		if e.Key == "" {
			return l10n.D.Tr(ctx, "(unknown)")
		}

		return e.Key
	default:
		return e.Key
	}
}

// shortDigestLen is how many hex digits of a sha256 digest docker's own
// CLI shows for an image ID.
const shortDigestLen = 12

// shortDigestKey shortens key's "@sha256:<hex>" suffix to shortDigestLen
// hex digits, leaving any other shape of key alone.
func shortDigestKey(key string) string {
	const marker = "@sha256:"

	i := strings.LastIndex(key, marker)
	if i < 0 || len(key)-i-len(marker) <= shortDigestLen {
		return key
	}

	return key[:i+len(marker)+shortDigestLen]
}

// formatBytes renders n as a human-scale size (1024-based, "KB"/"MB"/...
// labels rather than strictly correct "KiB"/"MiB" — matching the
// convention most CLI tools' -h output already uses, e.g. `ls -lh`).
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}

	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// ctlDialTimeout bounds how long pkgproxyctl waits to connect to and
// exchange one request/response with the daemon's stats socket, so a
// stale or wrong -socket-path fails fast with a clear error instead of
// hanging.
const ctlDialTimeout = 5 * time.Second

// ctlClient talks to a running daemon's -stats-socket-path.
type ctlClient struct {
	socketPath string
}

// httpClient returns an *http.Client that dials exclusively to
// c.socketPath over UNIX, ignoring whatever host:port a request URL
// names — so request URLs just need a placeholder host.
func (c *ctlClient) httpClient() *http.Client {
	dialer := net.Dialer{Timeout: ctlDialTimeout}

	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", c.socketPath)
			},
		},
		Timeout: ctlDialTimeout,
	}
}

// getJSON fetches path (e.g. "/pkgproxy/v1/stats") from the stats API and decodes
// its JSON body into v.
func (c *ctlClient) getJSON(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://pkgproxy-stats"+path, nil)
	if err != nil {
		return err
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return l10n.D.Errorf("cannot reach pkgproxy's stats socket (%s): %w", c.socketPath, err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return l10n.D.Errorf("cannot use pkgproxy's stats socket: %s answered HTTP %d", path, resp.StatusCode)
	}

	return json.NewDecoder(resp.Body).Decode(v)
}

// statsError is the error "pkgproxyctl stats" reports for err, the error
// of asking the stats API for the statistics: whether pkgproxy is not
// running, and what to do about it, when that is why.
func statsError(err error) error {
	if isDaemonStarting(err) {
		return l10n.D.Errorf("cannot show the statistics: %w", daemonNotRunning(err))
	}

	return err
}

// daemonNotRunning explains err, the error of reaching the stats socket of
// a pkgproxy that is not running: in a snap, with the commands that start
// it and show why it stopped. Commands wrap it in what they cannot do.
func daemonNotRunning(err error) error {
	if snapName := os.Getenv(snapInstanceNameEnvVar); snapName != "" {
		return l10n.D.Errorf("pkgproxy is not running. Start it with %q and see why it stopped with %q: %w",
			"sudo snap start "+snapName, "snap logs "+snapName, err)
	}

	return l10n.D.Errorf("pkgproxy is not running: %w", err)
}

// statsSocketPathUsage is the help of the -socket-path flag of the
// pkgproxyctl commands that talk to the stats socket.
const statsSocketPathUsage = "pkgproxy's stats socket (default: $SNAP_COMMON/stats.sock in the snap, otherwise /run/pkgproxy/stats.sock)"
