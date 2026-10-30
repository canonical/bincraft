// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package index tracks the expected hash of every pool/by-hash path known
// from the most recently parsed Release/Packages/Sources indices, so the
// proxy can verify a pool file against it before admitting it to the
// cache. See docs/design/apt.md §4.2 and §7.4.
package index

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/apt"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
)

// Lookup answers "what hash do we expect for this archive-relative path, if
// any" and is populated as a side effect of proxying Release/Packages/
// Sources fetches — see docs/design/apt.md §7.4.
type Lookup interface {
	// ExpectedHash returns the strongest known hash for path (relative
	// to the archive root, e.g. "pool/main/a/apt/apt.deb") within
	// archiveID, if any is known yet.
	ExpectedHash(ctx context.Context, archiveID, path string) (apt.Hash, bool, error)

	// UpdateEntries records hashes parsed from a Packages or Sources
	// file for archiveID.
	UpdateEntries(archiveID string, entries []apt.IndexEntry)

	// UpdateRelease records hashes parsed from a Release/InRelease file
	// for archiveID, given the suite directory the Release lives in
	// (e.g. "bookworm").
	UpdateRelease(archiveID, suiteDir string, rf *apt.ReleaseFile)
}

// Store is the in-memory Lookup implementation. It is populated as a side
// effect of proxying Release/Packages/Sources fetches (see
// docs/design/apt.md §7.4) — never a separate crawl.
type Store struct {
	// Logger receives a warning when UpdateEntries sees a path's hash
	// change between two fetches (see UpdateEntries). Nil means
	// slog.Default().
	Logger *slog.Logger

	mu       sync.RWMutex
	archives map[string]map[string][]apt.Hash // archiveID -> path -> hashes
}

// NewStore returns an empty Store.
func NewStore() *Store {
	return &Store{archives: map[string]map[string][]apt.Hash{}}
}

func (s *Store) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}

	return slog.Default()
}

// UpdateEntries records the expected hash for each IndexEntry parsed from a
// Packages or Sources file for archiveID — i.e. pool/** paths. Per
// docs/design/apt.md §4.2 (the first known hash wins, a mismatch is a hard
// error), these are treated as immutable: Debian archive policy
// guarantees a given Filename is never republished with different
// content, so the first hash recorded for a path wins. A later fetch
// reporting a genuinely different hash for the same path (a mirror
// inconsistency, or worse) is a conflict — logged, and the existing
// trusted hash is kept rather than silently overwritten. A later fetch
// that only adds hashes for algorithms not seen before (e.g. a second
// index also carrying SHA512) is not a conflict; it's merged in.
//
// This does not apply to UpdateRelease: the Release-listed paths it
// records (e.g. "main/binary-amd64/Packages.xz") are mutable index files
// that legitimately get a new hash on every suite refresh, so last-fetch-
// wins is correct there.
func (s *Store) UpdateEntries(archiveID string, entries []apt.IndexEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.archiveMapLocked(archiveID)

	for _, e := range entries {
		if len(e.Hashes) == 0 {
			continue
		}

		existing, ok := m[e.Filename]
		if !ok {
			m[e.Filename] = e.Hashes
			continue
		}

		merged, conflict := mergeHashes(existing, e.Hashes)
		if conflict {
			s.logger().Error(i18n.MarkForTranslation("apt indexes disagree about a file's hash; keeping the first one"),
				"archive", archiveID, logkey.Path, e.Filename)
			continue
		}

		m[e.Filename] = merged
	}
}

// mergeHashes combines existing and incoming hashes for one path: hashes
// for an algorithm present in both must agree (that's the whole point —
// same filename, so it should be the same bytes); a mismatch is reported
// as a conflict and existing is returned unchanged. Hashes for an
// algorithm only incoming carries are merged in as new information.
func mergeHashes(existing, incoming []apt.Hash) (merged []apt.Hash, conflict bool) {
	merged = existing

	for _, h := range incoming {
		var found bool

		for _, e := range existing {
			if e.Algo != h.Algo {
				continue
			}

			found = true

			if !strings.EqualFold(e.Hex, h.Hex) {
				return existing, true
			}

			break
		}

		if !found {
			merged = append(merged, h)
		}
	}

	return merged, false
}

// UpdateRelease records the expected hash for each entry in a parsed
// Release file, keyed by the path relative to the suite directory prefixed
// with "dists/<suite>/" so it lines up with request paths (e.g.
// "dists/bookworm/main/binary-amd64/Packages.xz").
func (s *Store) UpdateRelease(archiveID, suiteDir string, rf *apt.ReleaseFile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.archiveMapLocked(archiveID)

	for path, hashes := range rf.Entries {
		if len(hashes) > 0 {
			m["dists/"+suiteDir+"/"+path] = hashes
		}
	}
}

func (s *Store) archiveMapLocked(archiveID string) map[string][]apt.Hash {
	m, ok := s.archives[archiveID]
	if !ok {
		m = map[string][]apt.Hash{}
		s.archives[archiveID] = m
	}

	return m
}

// ExpectedHash implements Lookup.
func (s *Store) ExpectedHash(_ context.Context, archiveID, path string) (apt.Hash, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	hashes, ok := s.archives[archiveID][path]
	if !ok {
		return apt.Hash{}, false, nil
	}

	h, ok := apt.Strongest(hashes)

	return h, ok, nil
}
