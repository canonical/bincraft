// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package lxdindex tracks the expected SHA256 of every blob path known
// from the most recently parsed product catalog of each configured LXD
// simplestreams remote, so internal/lxdproxy can verify a blob against it
// before admitting it to the cache — and, per the strict-allowlist policy
// decided for this feature (docs/design/lxd.md §17.3), refuse to even fetch a
// path never seen this way at all. This mirrors internal/index's role for
// apt's Packages/Sources-derived pool/** hashes, keyed by remote name
// instead of archive host.
package lxdindex

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/simplestreams"
)

// DefaultCheckpointInterval is how often Run persists learned blob hashes
// to disk, mirroring stats.DefaultCheckpointInterval's role for cache
// hit/fetch counters.
const DefaultCheckpointInterval = 30 * time.Second

// normalizePath canonicalizes a mirror-relative path via path.Clean, so
// blob paths learned from a parsed product catalog (UpdateProduct) and
// paths looked up for an incoming request (ExpectedSHA256) always
// compare equal — even if the upstream catalog's own JSON happens to
// publish a non-canonical form (e.g. "images/./p/v1/x" instead of
// "images/p/v1/x") — matching internal/lxdproxy.cleanRelPath, which
// already path.Clean-normalizes every client request path before ever
// calling ExpectedSHA256. Without this, a legitimately cataloged item
// published under a non-canonical path could never be looked up
// successfully by any real client request.
func normalizePath(p string) string {
	return path.Clean(p)
}

// Lookup answers "what SHA256 do we expect for this path within this
// remote, if any" and is populated as a side effect of proxying
// streams/v1/index.json and product-catalog fetches.
type Lookup interface {
	// ExpectedSHA256 returns the SHA256 (lowercase hex) and size known
	// for path within remote, if any has been learned yet from a parsed
	// product catalog.
	ExpectedSHA256(remote, path string) (hex string, size int64, ok bool)

	// UpdateProduct records the file entries parsed from remote's
	// product catalog.
	UpdateProduct(remote string, files []simplestreams.FileEntry)

	// ExpectedIndexSHA256 returns the SHA256 remote's most recently
	// parsed stream index declared for the product catalog at
	// productPath, if any — the opportunistic secondary check described
	// in simplestreams.StreamIndex.ExpectedSHA256's doc comment.
	ExpectedIndexSHA256(remote, productPath string) (hex string, ok bool)

	// UpdateIndex records remote's most recently parsed stream index.
	UpdateIndex(remote string, si simplestreams.StreamIndex)
}

// Store is the in-memory Lookup implementation, optionally checkpointed
// to disk (see Open/Checkpoint/Run) so a daemon restart doesn't forget
// which blob paths it already admitted to the allowlist.
//
// Only the learned blob hashes (UpdateProduct) are persisted — not each
// remote's last-fetched StreamIndex (UpdateIndex): that's short-TTL,
// revalidated metadata, and ExpectedIndexSHA256 is already documented as
// "opportunistic, never load-bearing" (nothing else depends on it
// surviving a restart), unlike ExpectedSHA256, which serveBlob's strict
// allowlist genuinely enforces — the actual thing that broke without
// persistence: LXD's own client doesn't always re-fetch a remote's
// product catalog before requesting a blob it already trusts from an
// earlier session (its own cache, independent of and longer-lived than
// this process), so a restart-emptied Lookup wrongly 404s a blob this
// proxy had already legitimately verified once
// (gitlab.com/zygoon/pkgproxy#24, reproduced live: a real `snapcraft
// pack` failed this way after a routine pkgproxy restart).
type Store struct {
	// Logger receives a warning when UpdateProduct sees a path's hash
	// change between two fetches, and any Checkpoint failure from Run.
	// Nil means slog.Default().
	Logger *slog.Logger

	mu      sync.RWMutex
	remotes map[string]*remoteState
	dirty   bool

	path string // "" (NewStore) means Checkpoint/Run are no-ops
}

type remoteState struct {
	files map[string]fileHash       // path -> hash/size
	index simplestreams.StreamIndex // last-fetch-wins, never persisted
}

type fileHash struct {
	Hex  string `json:"hex"`
	Size int64  `json:"size"`
}

// checkpoint is the on-disk snapshot format written by Checkpoint and
// read by Open: remote name -> path -> hash/size.
type checkpoint struct {
	Remotes map[string]map[string]fileHash `json:"remotes"`
}

// NewStore returns an empty, unpersisted Store — Checkpoint and Run are
// no-ops on it. Used directly by tests, and anywhere an ephemeral
// (process-lifetime-only) Lookup is fine.
func NewStore() *Store {
	return &Store{remotes: map[string]*remoteState{}}
}

// Open loads path's last checkpoint, if any — a missing file is not an
// error, just an empty starting point (first run, or a fresh -cache-dir)
// — and returns a Store that Checkpoint/Run will persist to path.
// logger receives UpdateProduct hash-conflict warnings and Run's
// checkpoint-write failures; nil means slog.Default().
func Open(path string, logger *slog.Logger) (*Store, error) {
	s := &Store{Logger: logger, remotes: map[string]*remoteState{}, path: path}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}

		return nil, err
	}

	var cp checkpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		return nil, err
	}

	for remote, files := range cp.Remotes {
		s.remotes[remote] = &remoteState{files: files}
	}

	return s, nil
}

func (s *Store) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}

	return slog.Default()
}

func (s *Store) remoteStateLocked(remote string) *remoteState {
	rs, ok := s.remotes[remote]
	if !ok {
		rs = &remoteState{files: map[string]fileHash{}}
		s.remotes[remote] = rs
	}

	return rs
}

// UpdateProduct records the expected SHA256/size for each FileEntry
// parsed from remote's product catalog. Per docs/design/lxd.md §17.3, a given
// path within a remote is treated as immutable — simplestreams paths are
// versioned/serial-stamped, so a real mirror never republishes the same
// path with different content. A later fetch reporting a genuinely
// different hash for the same path is a conflict — logged, and the
// existing trusted hash is kept rather than silently overwritten.
func (s *Store) UpdateProduct(remote string, files []simplestreams.FileEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rs := s.remoteStateLocked(remote)

	for _, f := range files {
		if f.SHA256 == "" {
			continue
		}

		key := normalizePath(f.Path)

		existing, ok := rs.files[key]
		if !ok {
			rs.files[key] = fileHash{Hex: f.SHA256, Size: f.Size}
			s.dirty = true

			continue
		}

		if !strings.EqualFold(existing.Hex, f.SHA256) {
			s.logger().Error(i18n.MarkForTranslation("LXD image lists disagree about a file's hash; keeping the first one"),
				"remote", remote, logkey.Path, f.Path)
			continue
		}
	}
}

// ExpectedSHA256 implements Lookup.
func (s *Store) ExpectedSHA256(remote, reqPath string) (hex string, size int64, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rs, ok := s.remotes[remote]
	if !ok {
		return "", 0, false
	}

	fh, ok := rs.files[normalizePath(reqPath)]
	if !ok {
		return "", 0, false
	}

	return fh.Hex, fh.Size, true
}

// UpdateIndex implements Lookup. Unlike UpdateProduct, index.json is a
// mutable, revalidated document (docs/design/lxd.md §17.4), so last-fetch-
// wins is correct here. Not persisted (see Store's doc comment).
func (s *Store) UpdateIndex(remote string, si simplestreams.StreamIndex) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.remoteStateLocked(remote).index = si
}

// ExpectedIndexSHA256 implements Lookup.
func (s *Store) ExpectedIndexSHA256(remote, productPath string) (hex string, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rs, ok := s.remotes[remote]
	if !ok {
		return "", false
	}

	return rs.index.ExpectedSHA256(productPath)
}

// Checkpoint writes the currently learned blob hashes to disk if they've
// changed since the last checkpoint, atomically (temp file + rename,
// same shape as stats.Recorder.Checkpoint/fslocal's writes — a reader
// never observes a half-written file). A no-op on a Store built via
// NewStore (no path to write to).
func (s *Store) Checkpoint() error {
	if s == nil || s.path == "" {
		return nil
	}

	s.mu.Lock()

	if !s.dirty {
		s.mu.Unlock()
		return nil
	}

	cp := checkpoint{Remotes: make(map[string]map[string]fileHash, len(s.remotes))}
	for remote, rs := range s.remotes {
		cp.Remotes[remote] = maps.Clone(rs.files)
	}

	s.dirty = false

	s.mu.Unlock()

	data, err := json.Marshal(cp)
	if err != nil {
		return err
	}

	dir := filepath.Dir(s.path)

	tmp, err := os.CreateTemp(dir, ".lxdindex-*.json.tmp")
	if err != nil {
		return err
	}

	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // no-op once Rename below succeeds

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmpName, s.path)
}

// Run checkpoints every interval until ctx is canceled, then checkpoints
// once more for a clean final snapshot before returning. Intended to run
// in its own goroutine for the process's lifetime, mirroring
// stats.Recorder.Run. A no-op (returns immediately once ctx is done, no
// periodic ticking) on a Store built via NewStore.
func (s *Store) Run(ctx context.Context, interval time.Duration) {
	if s == nil || s.path == "" {
		return
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.checkpointAndLog()
		case <-ctx.Done():
			s.checkpointAndLog()
			return
		}
	}
}

func (s *Store) checkpointAndLog() {
	if err := s.Checkpoint(); err != nil {
		s.logger().Error(i18n.MarkForTranslation("cannot save the hashes of LXD image files"), logkey.Error, err)
	}
}
