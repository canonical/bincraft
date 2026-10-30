// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package lxdindex

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/simplestreams"
)

func TestStore_UpdateAndLookupRoundTrip(t *testing.T) {
	s := NewStore()

	s.UpdateProduct("images", []simplestreams.FileEntry{
		{Path: "images/a/rootfs.squashfs", SHA256: "aaaa", Size: 100, FType: "root.squashfs"},
	})

	hex, size, ok := s.ExpectedSHA256("images", "images/a/rootfs.squashfs")
	if !ok || hex != "aaaa" || size != 100 {
		t.Errorf("ExpectedSHA256 = %q, %d, %v, want aaaa, 100, true", hex, size, ok)
	}

	if _, _, ok := s.ExpectedSHA256("images", "images/unknown"); ok {
		t.Error("ExpectedSHA256 for an unknown path: ok = true, want false")
	}

	if _, _, ok := s.ExpectedSHA256("unknown-remote", "images/a/rootfs.squashfs"); ok {
		t.Error("ExpectedSHA256 for an unknown remote: ok = true, want false")
	}
}

func TestStore_PerRemoteIsolation(t *testing.T) {
	s := NewStore()

	s.UpdateProduct("images", []simplestreams.FileEntry{
		{Path: "same/path.bin", SHA256: "aaaa", Size: 1},
	})
	s.UpdateProduct("ubuntu", []simplestreams.FileEntry{
		{Path: "same/path.bin", SHA256: "bbbb", Size: 2},
	})

	if hex, _, _ := s.ExpectedSHA256("images", "same/path.bin"); hex != "aaaa" {
		t.Errorf("images remote hex = %q, want aaaa", hex)
	}

	if hex, _, _ := s.ExpectedSHA256("ubuntu", "same/path.bin"); hex != "bbbb" {
		t.Errorf("ubuntu remote hex = %q, want bbbb", hex)
	}
}

func TestStore_UpdateProduct_ConflictKeepsFirstKnownHash(t *testing.T) {
	s := &Store{Logger: slog.New(slog.DiscardHandler), remotes: map[string]*remoteState{}}

	s.UpdateProduct("images", []simplestreams.FileEntry{
		{Path: "p", SHA256: "aaaa", Size: 1},
	})
	s.UpdateProduct("images", []simplestreams.FileEntry{
		{Path: "p", SHA256: "bbbb", Size: 2},
	})

	hex, size, ok := s.ExpectedSHA256("images", "p")
	if !ok || hex != "aaaa" || size != 1 {
		t.Errorf("ExpectedSHA256 after conflict = %q, %d, %v, want aaaa, 1, true (first-known-hash-wins)", hex, size, ok)
	}
}

func TestStore_UpdateProduct_SkipsEmptyHash(t *testing.T) {
	s := NewStore()

	s.UpdateProduct("images", []simplestreams.FileEntry{
		{Path: "p", SHA256: "", Size: 1},
	})

	if _, _, ok := s.ExpectedSHA256("images", "p"); ok {
		t.Error("ExpectedSHA256 for an entry with no sha256: ok = true, want false")
	}
}

func TestStore_UpdateIndex_LastFetchWins(t *testing.T) {
	s := NewStore()

	s.UpdateIndex("images", simplestreams.StreamIndex{Index: map[string]simplestreams.StreamIndexEntry{
		"x": {Path: "streams/v1/images.json", SHA256: "first"},
	}})

	if hex, ok := s.ExpectedIndexSHA256("images", "streams/v1/images.json"); !ok || hex != "first" {
		t.Errorf("ExpectedIndexSHA256 = %q, %v, want first, true", hex, ok)
	}

	s.UpdateIndex("images", simplestreams.StreamIndex{Index: map[string]simplestreams.StreamIndexEntry{
		"x": {Path: "streams/v1/images.json", SHA256: "second"},
	}})

	if hex, ok := s.ExpectedIndexSHA256("images", "streams/v1/images.json"); !ok || hex != "second" {
		t.Errorf("ExpectedIndexSHA256 after update = %q, %v, want second, true (last-fetch-wins)", hex, ok)
	}
}

func TestStore_ExpectedIndexSHA256_UnknownRemote(t *testing.T) {
	s := NewStore()

	if _, ok := s.ExpectedIndexSHA256("unknown", "streams/v1/images.json"); ok {
		t.Error("ExpectedIndexSHA256 for an unknown remote: ok = true, want false")
	}
}

func TestStore_ConcurrentUpdateAndLookup(t *testing.T) {
	s := NewStore()

	var wg sync.WaitGroup

	for i := range 50 {
		wg.Add(2)

		go func(i int) {
			defer wg.Done()

			s.UpdateProduct("images", []simplestreams.FileEntry{
				{Path: "p", SHA256: "aaaa", Size: int64(i)},
			})
		}(i)

		go func() {
			defer wg.Done()

			s.ExpectedSHA256("images", "p")
		}()
	}

	wg.Wait()
}

// TestStore_UpdateProduct_NonCanonicalPathStillLookupUp guards a real
// bug found by code review: a catalog item published under a
// non-canonical path (e.g. containing "./") must still be found by a
// lookup for the path.Clean-normalized form, since that's what every
// real client request path already is by the time internal/lxdproxy
// calls ExpectedSHA256 (its cleanRelPath normalizes first).
func TestStore_UpdateProduct_NonCanonicalPathStillLooksUp(t *testing.T) {
	s := NewStore()

	s.UpdateProduct("images", []simplestreams.FileEntry{
		{Path: "images/./p/v1/rootfs.squashfs", SHA256: "aaaa", Size: 100},
	})

	hex, size, ok := s.ExpectedSHA256("images", "images/p/v1/rootfs.squashfs")
	if !ok || hex != "aaaa" || size != 100 {
		t.Errorf("ExpectedSHA256 for the normalized form = %q, %d, %v, want aaaa, 100, true", hex, size, ok)
	}

	// The reverse direction: a catalog with an already-canonical path
	// must still be found by a lookup for a non-canonical (but
	// equivalent) request path.
	s2 := NewStore()
	s2.UpdateProduct("images", []simplestreams.FileEntry{
		{Path: "images/p/v1/rootfs.squashfs", SHA256: "bbbb", Size: 50},
	})

	if hex, _, ok := s2.ExpectedSHA256("images", "images/./p/v1/rootfs.squashfs"); !ok || hex != "bbbb" {
		t.Errorf("ExpectedSHA256 for a non-canonical request path = %q, %v, want bbbb, true", hex, ok)
	}
}

// TestOpen_MissingFileIsEmptyStartingPoint verifies Open on a path with
// no existing checkpoint returns an empty, working Store rather than an
// error — first run, or a fresh -cache-dir.
func TestOpen_MissingFileIsEmptyStartingPoint(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "lxd-index.json"), nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	if _, _, ok := s.ExpectedSHA256("images", "p"); ok {
		t.Error("ExpectedSHA256 on a freshly Open()'d store: ok = true, want false")
	}
}

// TestCheckpoint_RoundTripsThroughOpen is the regression test for
// gitlab.com/zygoon/pkgproxy#24: a blob hash learned via UpdateProduct
// must survive a Checkpoint + process restart (simulated here by
// discarding the Store and calling Open again on the same path) — the
// exact scenario a real pkgproxy restart hit live, wrongly 404ing a
// blob path LXD's own client still trusted from before the restart.
func TestCheckpoint_RoundTripsThroughOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lxd-index.json")

	s, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	s.UpdateProduct("craft-com.ubuntu.cloud-buildd", []simplestreams.FileEntry{
		{Path: "resolute/release-20260717/resolute-server-cloudimg-amd64-lxd_combined.tar.gz", SHA256: "aaaa", Size: 12345},
	})

	if err := s.Checkpoint(); err != nil {
		t.Fatalf("Checkpoint() error = %v", err)
	}

	reopened, err := Open(path, nil)
	if err != nil {
		t.Fatalf("second Open() error = %v", err)
	}

	hex, size, ok := reopened.ExpectedSHA256("craft-com.ubuntu.cloud-buildd", "resolute/release-20260717/resolute-server-cloudimg-amd64-lxd_combined.tar.gz")
	if !ok || hex != "aaaa" || size != 12345 {
		t.Errorf("ExpectedSHA256 after restart = %q, %d, %v, want aaaa, 12345, true", hex, size, ok)
	}
}

// TestCheckpoint_DoesNotPersistIndex verifies UpdateIndex's data does
// not survive a Checkpoint/Open round trip — a deliberate scope
// boundary (see Store's doc comment): only the strict-allowlist blob
// hashes need to survive a restart, not the short-TTL, "opportunistic,
// never load-bearing" stream index.
func TestCheckpoint_DoesNotPersistIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lxd-index.json")

	s, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	s.UpdateIndex("images", simplestreams.StreamIndex{Index: map[string]simplestreams.StreamIndexEntry{
		"x": {Path: "streams/v1/images.json", SHA256: "first"},
	}})

	// UpdateIndex alone doesn't mark the store dirty (only UpdateProduct
	// does), so force a checkpoint write to prove the point regardless.
	s.mu.Lock()
	s.dirty = true
	s.mu.Unlock()

	if err := s.Checkpoint(); err != nil {
		t.Fatalf("Checkpoint() error = %v", err)
	}

	reopened, err := Open(path, nil)
	if err != nil {
		t.Fatalf("second Open() error = %v", err)
	}

	if _, ok := reopened.ExpectedIndexSHA256("images", "streams/v1/images.json"); ok {
		t.Error("ExpectedIndexSHA256 survived a Checkpoint/Open round trip, want it dropped")
	}
}

// TestCheckpoint_NoopOnNewStore verifies Checkpoint on a NewStore()
// (no path — never opened from disk) is a safe no-op, not an error.
func TestCheckpoint_NoopOnNewStore(t *testing.T) {
	s := NewStore()

	s.UpdateProduct("images", []simplestreams.FileEntry{
		{Path: "p", SHA256: "aaaa", Size: 1},
	})

	if err := s.Checkpoint(); err != nil {
		t.Errorf("Checkpoint() on a NewStore() error = %v, want nil", err)
	}
}

// TestCheckpoint_NoopWhenNotDirty verifies a second Checkpoint call with
// no intervening UpdateProduct doesn't rewrite the file — mirrors
// stats.Recorder's same guarantee.
func TestCheckpoint_NoopWhenNotDirty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lxd-index.json")

	s, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	s.UpdateProduct("images", []simplestreams.FileEntry{
		{Path: "p", SHA256: "aaaa", Size: 1},
	})

	if err := s.Checkpoint(); err != nil {
		t.Fatalf("first Checkpoint() error = %v", err)
	}

	// Backdate the file, so that a rewrite shows as a new mtime however
	// coarse the filesystem's timestamps are.
	past := time.Unix(1_000_000_000, 0)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatalf("backdating the first checkpoint: %v", err)
	}

	if err := s.Checkpoint(); err != nil {
		t.Fatalf("second Checkpoint() error = %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after second checkpoint: %v", err)
	}

	if !info.ModTime().Equal(past) {
		t.Errorf("file was rewritten by a no-op Checkpoint: mtime %v -> %v", past, info.ModTime())
	}
}

// TestRun_ChecksPointOnCancelForCleanFinalSnapshot verifies Run persists
// a final checkpoint when ctx is canceled, even before the first ticker
// interval elapses — mirrors stats.Recorder.Run's same guarantee, so a
// clean shutdown never loses the most recently learned blob hash.
func TestRun_ChecksPointOnCancelForCleanFinalSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lxd-index.json")

	s, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	s.UpdateProduct("images", []simplestreams.FileEntry{
		{Path: "p", SHA256: "aaaa", Size: 1},
	})

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})

	go func() {
		s.Run(ctx, time.Hour) // long enough that only the final checkpoint-on-cancel matters
		close(done)
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after ctx cancellation")
	}

	reopened, err := Open(path, nil)
	if err != nil {
		t.Fatalf("second Open() error = %v", err)
	}

	if _, _, ok := reopened.ExpectedSHA256("images", "p"); !ok {
		t.Error("ExpectedSHA256 after Run's final checkpoint: ok = false, want true")
	}
}
