// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// t0 is minute-, hour-, and day-aligned, so every tier's alignedStart
// leaves it untouched — keeps the arithmetic in these tests simple.
var t0 = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

// newTestRecorder returns a Recorder whose clock is a *time.Time the
// caller can advance directly, for deterministic ladder tests.
func newTestRecorder(t *testing.T, clock *time.Time) *Recorder {
	t.Helper()

	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	r.Now = func() time.Time { return *clock }

	return r
}

func TestLadder_TouchAccumulatesWithinSameMinute(t *testing.T) {
	clock := t0
	r := newTestRecorder(t, &clock)

	r.RecordAptServe("k", 10, 10, false)
	r.RecordAptServe("k", 10, 10, true)
	r.RecordAptServe("k", 10, 10, true)

	clock = t0.Add(30 * time.Second) // still inside the same minute bucket

	r.RecordAptServe("k", 10, 10, true)

	entries, _ := r.TopSinceByBytesSaved(t0.Add(-time.Hour), 0)
	if len(entries) != 1 || entries[0].Hits != 3 || entries[0].Fetches != 1 {
		t.Fatalf("entries = %+v, want one entry with Hits=3 Fetches=1", entries)
	}
}

// TestLadder_SnapRollupSizeIsMostRecentRevision is
// TestTopByBytesSaved_SnapRollupSizeIsMostRecentRevision (stats_test.go)
// for the windowed report path (appendSnapEntriesSince): SizeBytes must
// still be the most-recently-active revision's size, not left at 0 or
// picked arbitrarily.
func TestLadder_SnapRollupSizeIsMostRecentRevision(t *testing.T) {
	clock := t0
	r := newTestRecorder(t, &clock)

	r.RecordSnapBlobServe("hash-rev1", 100, 100, false)
	r.RecordSnapBlobServe("hash-rev1", 100, 100, true)
	r.AssociateSnap("hash-rev1", "hello-world", 1)

	clock = t0.Add(time.Hour)

	r.RecordSnapBlobServe("hash-rev2", 200, 200, false)
	r.RecordSnapBlobServe("hash-rev2", 200, 200, true)
	r.AssociateSnap("hash-rev2", "hello-world", 2)

	entries, _ := r.TopSinceByBytesSaved(t0.Add(-time.Hour), 0)
	if len(entries) != 1 {
		t.Fatalf("entries = %+v, want exactly one rolled-up entry", entries)
	}

	if got := entries[0].SizeBytes; got != 200 {
		t.Errorf("SizeBytes = %d, want 200 (rev2's size, the more recently active revision)", got)
	}
}

// TestLadder_WindowWithinFinestTier touches once a minute for 35 minutes
// (past tier0's 30-row capacity, so the oldest 4 minute-buckets are
// evicted from tier0 and only survive, consolidated, in tier1) and checks
// that a since within tier0's own 30-minute horizon gets an exact,
// minute-resolution answer using only tier0.
func TestLadder_WindowWithinFinestTier(t *testing.T) {
	clock := t0
	r := newTestRecorder(t, &clock)

	for range 35 {
		r.RecordAptServe("k", 10, 10, true)

		clock = clock.Add(time.Minute)
	}

	clock = clock.Add(-time.Minute) // clock is one minute past the last touch; rewind to it

	// now = t0+34m (time of the last touch). since = now-10m = t0+24m,
	// exactly the moment of the 25th touch (index 24) — touches at
	// indices 24..34 (11 of them) fall in [since, now).
	since := clock.Add(-10 * time.Minute)

	entries, actualSince := r.TopSinceByBytesSaved(since, 0)
	if !actualSince.Equal(since) {
		t.Errorf("actualSince = %v, want %v (unclamped, well within the ladder's horizon)", actualSince, since)
	}

	if len(entries) != 1 || entries[0].Hits != 11 {
		t.Fatalf("entries = %+v, want one entry with Hits=11", entries)
	}
}

// TestLadder_CoarserTierIncludesUncascadedFinerOpenBuckets is the
// regression test for the "still-open, not-yet-cascaded" bug: once since
// predates tier0's 30-minute horizon, TopSinceByBytesSaved falls back
// to tier1 — which only has cascaded data from tier0's *closed* buckets.
// The still-open tier0 bucket (the most recent touch, not yet cascaded)
// must still be added in, or the freshest activity silently disappears.
func TestLadder_CoarserTierIncludesUncascadedFinerOpenBuckets(t *testing.T) {
	clock := t0
	r := newTestRecorder(t, &clock)

	for range 35 {
		r.RecordAptServe("k", 10, 10, true)

		clock = clock.Add(time.Minute)
	}

	clock = clock.Add(-time.Minute) // rewind to the time of the last touch

	since := clock.Add(-40 * time.Minute) // older than tier0's 30m horizon

	entries, _ := r.TopSinceByBytesSaved(since, 0)
	if len(entries) != 1 || entries[0].Hits != 35 {
		t.Fatalf("entries = %+v, want one entry with Hits=35 (all 35 touches, none dropped)", entries)
	}
}

func TestLadder_SinceOlderThanHorizonIsClamped(t *testing.T) {
	clock := t0
	r := newTestRecorder(t, &clock)

	r.RecordAptServe("k", 10, 10, true)

	clock = t0.Add(time.Hour)

	since := t0.Add(-1000 * 24 * time.Hour) // far older than the ladder's ~2mo reach
	entries, actualSince := r.TopSinceByBytesSaved(since, 0)

	wantHorizon := ladderHorizon(clock)
	if !actualSince.Equal(wantHorizon) {
		t.Errorf("actualSince = %v, want the clamped ladder horizon %v", actualSince, wantHorizon)
	}

	if len(entries) != 1 || entries[0].Hits != 1 {
		t.Fatalf("entries = %+v, want the one recorded hit still present after clamping", entries)
	}
}

func TestLadder_KeyWithNoActivityInWindowIsOmitted(t *testing.T) {
	clock := t0
	r := newTestRecorder(t, &clock)

	r.RecordAptServe("k", 10, 10, true)

	clock = t0.Add(time.Hour) // well past tier0's 30-minute reach, but within tier1's

	entries, _ := r.TopSinceByBytesSaved(clock.Add(-time.Minute), 0)
	if len(entries) != 0 {
		t.Fatalf("entries = %+v, want none: the only hit happened an hour before the window", entries)
	}
}

// TestCheckpoint_ConcurrentWithRecordDoesNotRaceOnLadder stresses
// Checkpoint's clone step against concurrent Record*Serve calls under -race
// — regression coverage for the deep-copy fix in cloneAptMap/
// cloneSnapMap/cloneGoMap (a shallow maps.Clone would leave each entry's
// Trace ladder, and its Rows slices, shared with the live map, so a
// concurrent touch mutating it while Checkpoint marshals unlocked would
// race).
func TestCheckpoint_ConcurrentWithRecordDoesNotRaceOnLadder(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	var wg sync.WaitGroup

	wg.Add(2)

	go func() {
		defer wg.Done()

		for range 200 {
			r.RecordAptServe("k", 10, 10, true)
		}
	}()

	go func() {
		defer wg.Done()

		for range 200 {
			_ = r.Checkpoint()
		}
	}()

	wg.Wait()
}

func TestCheckpoint_RoundTripsLadderTrace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")
	clock := t0

	r, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	r.Now = func() time.Time { return clock }

	r.RecordAptServe("k", 10, 10, true)

	clock = clock.Add(2 * time.Minute)

	r.RecordAptServe("k", 10, 10, true)

	if err := r.Checkpoint(); err != nil {
		t.Fatalf("Checkpoint() error = %v", err)
	}

	reopened, err := Open(path, nil)
	if err != nil {
		t.Fatalf("re-Open() error = %v", err)
	}

	reopened.Now = func() time.Time { return clock }

	entries, _ := reopened.TopSinceByBytesSaved(t0.Add(-time.Hour), 0)
	if len(entries) != 1 || entries[0].Hits != 2 {
		t.Fatalf("entries after reopen = %+v, want one entry with Hits=2", entries)
	}
}
