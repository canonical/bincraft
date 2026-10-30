// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package stats

import "time"

// ladderTier describes one resolution tier of a ladder: up to Rows
// consolidated samples, each covering one Resolution-wide slice of time —
// so the tier as a whole covers Resolution*Rows of history once full.
type ladderTier struct {
	Resolution time.Duration
	Rows       int
}

// ladderTiers is the fixed multi-resolution schedule every entry's ladder
// uses, finest first: recent history is exact to the minute, then to the
// hour, then to the day, covering roughly two months total. Beyond that,
// Recorder's cumulative counters (never pruned) remain the exact answer
// for "since forever" — an explicit -r older than this only loses
// precision, it never loses data (see ladderHorizon).
var ladderTiers = []ladderTier{
	{Resolution: time.Minute, Rows: 30},    // last 30m, minute resolution
	{Resolution: time.Hour, Rows: 48},      // last 2d, hour resolution
	{Resolution: 24 * time.Hour, Rows: 60}, // last ~2mo, day resolution
}

// ladderHorizon is the oldest time any ladder can ever answer exactly: the
// coarsest tier's full span, since it alone has the largest reach.
func ladderHorizon(now time.Time) time.Time {
	coarsest := ladderTiers[len(ladderTiers)-1]

	return now.Add(-coarsest.Resolution * time.Duration(coarsest.Rows))
}

// bucketRow is one consolidated sample: Hits/Fetches, and the bytes the
// hits saved, accumulated over [Start, Start+tier's Resolution). Start is
// a Unix-seconds timestamp; zero means "never touched".
type bucketRow struct {
	Start   int64 `json:"start"`
	Hits    int64 `json:"hits"`
	Fetches int64 `json:"fetches"`
	Saved   int64 `json:"saved,omitempty"`
}

// end returns row's exclusive end time (Unix seconds) given its tier's
// resolution, or 0 if the row was never touched.
func (row bucketRow) end(resolution time.Duration) int64 {
	if row.Start == 0 {
		return 0
	}

	return row.Start + int64(resolution/time.Second)
}

// tierLadder is one resolution tier's ring buffer of closed samples, plus
// the currently-accumulating Open sample (not yet closed because its span
// hasn't elapsed).
type tierLadder struct {
	Rows []bucketRow `json:"rows"`
	Open bucketRow   `json:"open"`
}

// ladder is one cache key's full multi-resolution history, one tierLadder
// per entry in ladderTiers (same index).
type ladder struct {
	Tiers []tierLadder `json:"tiers"`
}

// newLadder allocates a ladder with one (empty, never-touched) tierLadder
// per ladderTiers entry.
func newLadder() *ladder {
	return &ladder{Tiers: make([]tierLadder, len(ladderTiers))}
}

// clone deep-copies l, including every tier's Rows slice — required
// because Checkpoint marshals a cloned snapshot after releasing the lock
// that otherwise protects concurrent Record*Serve calls from touching the
// same ladder (see cloneAptMap and friends in stats.go). A nil l clones to
// nil.
func (l *ladder) clone() *ladder {
	if l == nil {
		return nil
	}

	out := &ladder{Tiers: make([]tierLadder, len(l.Tiers))}

	for i, t := range l.Tiers {
		out.Tiers[i] = tierLadder{Rows: append([]bucketRow(nil), t.Rows...), Open: t.Open}
	}

	return out
}

// lastTouch returns the aligned start (Unix seconds) of tier 0's
// currently-open bucket — a coarse, minute-resolution "when was this key
// last active" signal. touch keeps this current on every call via
// roll(0, now), so it only ever moves forward. Used by
// appendSnapEntries/appendSnapEntriesSince to pick which cached
// revision's size best represents a multi-revision snap-name rollup (see
// Entry's doc comment). A nil l (key never touched) returns 0 — always
// the lowest possible value, so a snapEntry that was only ever named via
// Recorder.AssociateSnap and never actually served (Trace stays nil)
// never wins that comparison against one that was.
func (l *ladder) lastTouch() int64 {
	if l == nil {
		return 0
	}

	return l.Tiers[0].Open.Start
}

// touch records one hit (which saved saved bytes) or fetch at time now:
// it first rolls tier 0's open bucket forward to cover now (closing and
// cascading stale buckets up the chain as needed — see roll), then adds
// the hit/fetch to it.
func (l *ladder) touch(now time.Time, hit bool, saved int64) {
	l.roll(0, now)

	if hit {
		l.Tiers[0].Open.Hits++
		l.Tiers[0].Open.Saved += saved
	} else {
		l.Tiers[0].Open.Fetches++
	}
}

// roll brings tier i's open bucket up to date with now: while now has
// moved past the open bucket's span, it closes that bucket (appending it
// to Rows, evicting the oldest entry once Rows is full), cascades its
// value into tier i+1 (recursively rolling that tier first, so the
// cascade lands in a bucket correctly positioned for the closing bucket's
// own Start — not now, which may be much later after a long gap), and
// opens the next bucket.
//
// A tier untouched for longer than its entire span (Resolution*Rows) has
// nothing left worth single-stepping through — every intervening bucket
// would end up empty (touch is only ever called when there's an actual
// hit/fetch) and evicted anyway — so roll jumps straight to a fresh bucket
// aligned to now instead of iterating.
func (l *ladder) roll(i int, now time.Time) {
	if i >= len(ladderTiers) {
		return
	}

	tier := &l.Tiers[i]
	spec := ladderTiers[i]
	resSec := int64(spec.Resolution / time.Second)

	if tier.Open.Start == 0 {
		tier.Open.Start = alignedStart(now, resSec)
		return
	}

	elapsed := now.Unix() - tier.Open.Start
	if elapsed < resSec {
		return
	}

	closed := tier.Open
	tier.Rows = append(tier.Rows, closed)

	if len(tier.Rows) > spec.Rows {
		tier.Rows = tier.Rows[len(tier.Rows)-spec.Rows:]
	}

	l.roll(i+1, time.Unix(closed.Start, 0))
	l.addToOpen(i+1, closed)

	if elapsed >= resSec*int64(spec.Rows) {
		tier.Rows = nil
		tier.Open = bucketRow{Start: alignedStart(now, resSec)}

		return
	}

	tier.Open = bucketRow{Start: closed.Start + resSec}

	l.roll(i, now) // now may still be past the freshly-opened bucket's span
}

// addToOpen folds row's counts into tier i's open bucket — used by roll to
// cascade a just-closed child bucket into its parent tier.
func (l *ladder) addToOpen(i int, row bucketRow) {
	if i >= len(ladderTiers) {
		return
	}

	l.Tiers[i].Open.Hits += row.Hits
	l.Tiers[i].Open.Fetches += row.Fetches
	l.Tiers[i].Open.Saved += row.Saved
}

// alignedStart rounds t down to the nearest resSec-second boundary, so a
// tier's buckets land on a consistent grid rather than drifting based on
// exactly when a key happened to first be touched.
func alignedStart(t time.Time, resSec int64) int64 {
	unix := t.Unix()

	return unix - unix%resSec
}

// sum aggregates l's hits/fetches, and the bytes the hits saved, for the
// window [since, now). It picks
// the finest "base" tier whose fixed horizon (now - Resolution*Rows)
// reaches back to since, and reads that tier's Rows/Open for the
// historical detail — never mixing a second tier's Rows in, since a
// coarser tier's buckets already include cascaded totals for the period
// its finer siblings still separately retain, and summing both would
// double-count.
//
// Every tier finer than base also has its own Open bucket added in
// unconditionally: that bucket, by construction, only cascades into its
// parent tier once it closes (see ladder.roll), so it represents activity
// not yet reflected anywhere in base — omitting it would silently drop
// the most recent activity whenever a query's since is old enough to
// select a coarser base tier.
//
// A nil l (key never recorded) sums to zero.
func (l *ladder) sum(since, now time.Time) (hits, fetches, saved int64) {
	if l == nil {
		return 0, 0, 0
	}

	base := len(ladderTiers) - 1

	for i, spec := range ladderTiers {
		if i >= len(l.Tiers) {
			base = len(l.Tiers) - 1

			break
		}

		horizon := now.Add(-spec.Resolution * time.Duration(spec.Rows))
		if !since.Before(horizon) {
			base = i

			break
		}
	}

	if base < 0 || base >= len(l.Tiers) {
		return 0, 0, 0
	}

	spec := ladderTiers[base]
	tier := l.Tiers[base]

	for _, row := range tier.Rows {
		if row.end(spec.Resolution) > since.Unix() {
			hits += row.Hits
			fetches += row.Fetches
			saved += row.Saved
		}
	}

	if tier.Open.end(spec.Resolution) > since.Unix() {
		hits += tier.Open.Hits
		fetches += tier.Open.Fetches
		saved += tier.Open.Saved
	}

	for j := range base {
		open := l.Tiers[j].Open
		if open.end(ladderTiers[j].Resolution) > since.Unix() {
			hits += open.Hits
			fetches += open.Fetches
			saved += open.Saved
		}
	}

	return hits, fetches, saved
}

// fillSaved sets every bucket's Saved to size times its hits: what a
// checkpoint from before Saved was recorded says the hits saved.
func (l *ladder) fillSaved(size int64) {
	if l == nil {
		return
	}

	for i := range l.Tiers {
		t := &l.Tiers[i]

		for j := range t.Rows {
			t.Rows[j].Saved = size * t.Rows[j].Hits
		}

		t.Open.Saved = size * t.Open.Hits
	}
}
