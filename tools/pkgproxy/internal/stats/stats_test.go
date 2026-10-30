// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestRecordAptServe_HitsAndFetches(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	r.RecordAptServe("debian/pool/main/h/hello/hello_2.10-3_amd64.deb", 1000, 1000, false)
	r.RecordAptServe("debian/pool/main/h/hello/hello_2.10-3_amd64.deb", 1000, 1000, true)
	r.RecordAptServe("debian/pool/main/h/hello/hello_2.10-3_amd64.deb", 1000, 1000, true)

	entries := r.TopByBytesSaved(0)
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}

	e := entries[0]
	if e.Type != TypeApt || e.Hits != 2 || e.Fetches != 1 || e.SizeBytes != 1000 || e.BytesSaved != 2000 {
		t.Errorf("entry = %+v, want Type=apt Hits=2 Fetches=1 SizeBytes=1000 BytesSaved=2000", e)
	}
}

func TestTopByBytesSaved_OrdersDescendingAndExcludesNeverHit(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	// Small file, many hits: 10 * 100 = 1000 bytes saved.
	r.RecordAptServe("small", 10, 10, false)

	for range 10 {
		r.RecordAptServe("small", 10, 10, true)
	}

	// Big file, one hit: 5000 * 1 = 5000 bytes saved — should rank first.
	r.RecordAptServe("big", 5000, 5000, false)
	r.RecordAptServe("big", 5000, 5000, true)

	// Fetched but never hit — must not appear in the report at all.
	r.RecordAptServe("never-hit", 999999, 999999, false)

	entries := r.TopByBytesSaved(0)
	if len(entries) != 2 {
		t.Fatalf("len(entries) = %d, want 2 (never-hit must be excluded): %+v", len(entries), entries)
	}

	if entries[0].Key != "big" || entries[1].Key != "small" {
		t.Errorf("order = [%s, %s], want [big, small]", entries[0].Key, entries[1].Key)
	}
}

func TestTopByBytesSaved_Limit(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	for _, key := range []string{"a", "b", "c"} {
		r.RecordAptServe(key, 10, 10, false)
		r.RecordAptServe(key, 10, 10, true)
	}

	if got := len(r.TopByBytesSaved(2)); got != 2 {
		t.Errorf("len(TopByBytesSaved(2)) = %d, want 2", got)
	}

	if got := len(r.TopByBytesSaved(0)); got != 3 {
		t.Errorf("len(TopByBytesSaved(0)) = %d, want 3 (0 means unbounded)", got)
	}
}

func TestTopByBytesSaved_RollsUpSnapsByName(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	// Two revisions of the same snap.
	r.RecordSnapBlobServe("hash-rev1", 100, 100, false)
	r.RecordSnapBlobServe("hash-rev1", 100, 100, true)
	r.AssociateSnap("hash-rev1", "hello-world", 1)

	r.RecordSnapBlobServe("hash-rev2", 200, 200, false)
	r.RecordSnapBlobServe("hash-rev2", 200, 200, true)
	r.RecordSnapBlobServe("hash-rev2", 200, 200, true)
	r.AssociateSnap("hash-rev2", "hello-world", 2)

	entries := r.TopByBytesSaved(0)
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1: %+v", len(entries), entries)
	}

	e := entries[0]
	if e.Type != TypeSnap || e.Key != "hello-world" {
		t.Errorf("Type/Key = %q/%q, want snap/hello-world", e.Type, e.Key)
	}

	// fetches (rolled-up download count): (1 fetch + 1 hit) + (1 fetch + 2 hits) = 5
	if e.Fetches != 5 {
		t.Errorf("Fetches = %d, want 5", e.Fetches)
	}

	// hits: 1 + 2 = 3
	if e.Hits != 3 {
		t.Errorf("Hits = %d, want 3", e.Hits)
	}

	// bytes-saved: (1 hit * 100) + (2 hits * 200) = 500
	if e.BytesSaved != 500 {
		t.Errorf("BytesSaved = %d, want 500", e.BytesSaved)
	}
}

// TestTopByBytesSaved_SnapRollupSizeIsMostRecentRevision verifies a
// snap-name rollup's SizeBytes is the most-recently-active revision's
// size, not left at 0 — the "go" snap in `pkgproxyctl stats` showing
// "0 B" despite real, correctly-computed bytes-saved was confusing
// enough in practice to file as a bug (gitlab.com/zygoon/pkgproxy#21)
// even though it was working as originally designed.
func TestTopByBytesSaved_SnapRollupSizeIsMostRecentRevision(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := base
	r.Now = func() time.Time { return now }

	// rev1, served (fetch + hit) at base.
	r.RecordSnapBlobServe("hash-rev1", 100, 100, false)
	r.RecordSnapBlobServe("hash-rev1", 100, 100, true)
	r.AssociateSnap("hash-rev1", "hello-world", 1)

	// rev2, a different size, served an hour later — the more recently
	// active revision.
	now = base.Add(time.Hour)

	r.RecordSnapBlobServe("hash-rev2", 200, 200, false)
	r.RecordSnapBlobServe("hash-rev2", 200, 200, true)
	r.AssociateSnap("hash-rev2", "hello-world", 2)

	entries := r.TopByBytesSaved(0)
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1: %+v", len(entries), entries)
	}

	if got := entries[0].SizeBytes; got != 200 {
		t.Errorf("SizeBytes = %d, want 200 (rev2's size, the more recently active revision)", got)
	}
}

func TestTopByBytesSaved_UnassociatedSnapBlobGroupsUnderEmptyKey(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	r.RecordSnapBlobServe("mystery-hash", 42, 42, false)
	r.RecordSnapBlobServe("mystery-hash", 42, 42, true)

	entries := r.TopByBytesSaved(0)
	if len(entries) != 1 || entries[0].Type != TypeSnap || entries[0].Key != "" {
		t.Fatalf("entries = %+v, want one snap entry with Key \"\"", entries)
	}
}

func TestAssociateSnap_EmptyNameIsNoop(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	r.RecordSnapBlobServe("h", 1, 1, false)
	r.RecordSnapBlobServe("h", 1, 1, true)
	r.AssociateSnap("h", "", 5) // must not panic or corrupt state

	entries := r.TopByBytesSaved(0)
	if len(entries) != 1 || entries[0].Type != TypeSnap || entries[0].Key != "" {
		t.Fatalf("entries = %+v, want the entry to remain unnamed", entries)
	}
}

func TestCheckpoint_RoundTripsThroughOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")

	r, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	r.RecordAptServe("debian/pool/main/h/hello/hello.deb", 1000, 1000, false)
	r.RecordAptServe("debian/pool/main/h/hello/hello.deb", 1000, 1000, true)
	r.RecordSnapBlobServe("hash1", 500, 500, false)
	r.RecordSnapBlobServe("hash1", 500, 500, true)
	r.AssociateSnap("hash1", "hello-world", 3)

	if err := r.Checkpoint(); err != nil {
		t.Fatalf("Checkpoint() error = %v", err)
	}

	reopened, err := Open(path, nil)
	if err != nil {
		t.Fatalf("re-Open() error = %v", err)
	}

	entries := reopened.TopByBytesSaved(0)

	var aptEntry, snapEntry *Entry

	for i, e := range entries {
		switch e.Type {
		case TypeApt:
			aptEntry = &entries[i]
		case TypeSnap:
			snapEntry = &entries[i]
		}
	}

	if aptEntry == nil || aptEntry.Hits != 1 || aptEntry.Fetches != 1 {
		t.Errorf("apt entry after reopen = %+v", aptEntry)
	}

	if snapEntry == nil || snapEntry.Key != "hello-world" || snapEntry.Hits != 1 {
		t.Errorf("snap entry after reopen = %+v", snapEntry)
	}
}

func TestCheckpoint_NoopWhenNotDirty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")

	r, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	// Nothing recorded — Checkpoint should not even create the file.
	if err := r.Checkpoint(); err != nil {
		t.Fatalf("Checkpoint() error = %v", err)
	}

	if _, err := Open(path, nil); err != nil {
		t.Fatalf("re-Open() of a never-written checkpoint should still succeed: %v", err)
	}
}

func TestRun_ChecksPointOnCancelForCleanFinalSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")

	r, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	r.RecordAptServe("k", 10, 10, false)

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})

	go func() {
		defer close(done)
		r.Run(ctx, time.Hour) // long enough that only the final on-cancel checkpoint fires
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after ctx cancellation")
	}

	if _, err := Open(path, nil); err != nil {
		t.Fatalf("checkpoint file missing after Run returned: %v", err)
	}
}

func TestNilRecorder_MethodsAreNoops(t *testing.T) {
	var r *Recorder

	r.RecordAptServe("k", 1, 1, true)
	r.RecordSnapBlobServe("h", 1, 1, true)
	r.AssociateSnap("h", "name", 1)

	if got := r.TopByBytesSaved(0); got != nil {
		t.Errorf("TopByBytesSaved on nil Recorder = %v, want nil", got)
	}

	if err := r.Checkpoint(); err != nil {
		t.Errorf("Checkpoint on nil Recorder = %v, want nil", err)
	}

	r.Run(context.Background(), time.Second) // must return immediately, not panic
}

func TestRecordDockerServe_ReportedAndCheckpointed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")

	r, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	const key = "library/debian@sha256:0123"

	r.RecordDockerServe(key, 1000, 1000, false)
	r.RecordDockerServe(key, 1000, 1000, true)

	if err := r.Checkpoint(); err != nil {
		t.Fatalf("Checkpoint() error = %v", err)
	}

	reopened, err := Open(path, nil)
	if err != nil {
		t.Fatalf("re-Open() error = %v", err)
	}

	want := Entry{Type: TypeDocker, Key: key, Content: true, SizeBytes: 1000, Hits: 1, Fetches: 1, BytesSaved: 1000}

	if entries := reopened.TopByBytesSaved(0); len(entries) != 1 || entries[0] != want {
		t.Errorf("all-time entries after reopen = %+v, want [%+v]", entries, want)
	}

	if entries, _ := reopened.TopSinceByBytesSaved(time.Now().Add(-time.Minute), 0); len(entries) != 1 || entries[0] != want {
		t.Errorf("windowed entries after reopen = %+v, want [%+v]", entries, want)
	}
}

// TestRecordServe_SavedIsWhatTheHitsSent: a hit saves what it sent,
// which a HEAD, a 304 or a Range request make less than the object, and
// still counts as a hit. A fetch saves nothing.
func TestRecordServe_SavedIsWhatTheHitsSent(t *testing.T) {
	clock := t0
	r := newTestRecorder(t, &clock)

	r.RecordGoServe("m/@v/v1.0.0.zip", 1000, 1000, false) // the fetch
	r.RecordGoServe("m/@v/v1.0.0.zip", 1000, 0, true)     // HEAD or 304
	r.RecordGoServe("m/@v/v1.0.0.zip", 1000, 100, true)   // a range
	r.RecordGoServe("m/@v/v1.0.0.zip", 1000, 1000, true)  // a GET

	want := Entry{Type: TypeGoMod, Key: "m/@v/v1.0.0.zip", Content: true, SizeBytes: 1000, Hits: 3, Fetches: 1, BytesSaved: 1100}

	if entries := r.TopByBytesSaved(0); len(entries) != 1 || entries[0] != want {
		t.Errorf("all-time entries = %+v, want [%+v]", entries, want)
	}

	if entries, _ := r.TopSinceByBytesSaved(t0.Add(-time.Minute), 0); len(entries) != 1 || entries[0] != want {
		t.Errorf("windowed entries = %+v, want [%+v]", entries, want)
	}

	if saved := r.BytesSaved(); saved[TypeGoMod] != 1100 {
		t.Errorf("BytesSaved = %v, want go 1100", saved)
	}
}

// TestOpen_FillsInSavedOfAVersion0Checkpoint: a checkpoint written before
// the bytes saved were recorded reads as every hit having sent the whole
// object, all-time and windowed, which is how they were counted then.
func TestOpen_FillsInSavedOfAVersion0Checkpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")

	start := t0.Unix()
	v0 := `{"apt":{"k":{"hits":2,"fetches":1,"size":10,"trace":{"tiers":[` +
		`{"rows":null,"open":{"start":` + itoa(start) + `,"hits":2,"fetches":1}},` +
		`{"rows":null,"open":{"start":` + itoa(start) + `,"hits":0,"fetches":0}},` +
		`{"rows":null,"open":{"start":` + itoa(start) + `,"hits":0,"fetches":0}}]}}},` +
		`"snap":{"h":{"hits":3,"fetches":0,"size":7,"name":"hello"}}}`

	if err := os.WriteFile(path, []byte(v0), 0o600); err != nil {
		t.Fatal(err)
	}

	r, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	clock := t0.Add(30 * time.Second)
	r.Now = func() time.Time { return clock }

	want := map[string]int64{"k": 20, "hello": 21}

	for _, e := range r.TopByBytesSaved(0) {
		if e.BytesSaved != want[e.Key] {
			t.Errorf("all-time %s: bytes saved = %d, want %d", e.Key, e.BytesSaved, want[e.Key])
		}
	}

	entries, _ := r.TopSinceByBytesSaved(t0.Add(-time.Minute), 0)
	if len(entries) != 1 || entries[0].BytesSaved != 20 {
		t.Errorf("windowed entries = %+v, want k saving 20", entries)
	}

	// Written back as the current version, it is not filled in again.
	r.RecordAptServe("k", 10, 0, true)

	if err := r.Checkpoint(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range reopened.TopByBytesSaved(0) {
		if e.Key == "k" && (e.Hits != 3 || e.BytesSaved != 20) {
			t.Errorf("reopened k = %+v, want 3 hits saving 20", e)
		}
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
