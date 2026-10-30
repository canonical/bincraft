// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"os"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/apt"
)

func TestUpdateEntriesAndExpectedHash(t *testing.T) {
	ctx := t.Context()

	f, err := os.Open("../../testdata/apt/debian/packages-snippet.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	entries, err := apt.ParsePackagesIndex(f)
	if err != nil {
		t.Fatal(err)
	}

	s := NewStore()
	s.UpdateEntries("deb.debian.org", entries)

	h, ok, err := s.ExpectedHash(ctx, "deb.debian.org", "pool/main/0/0ad/0ad_0.0.26-3_amd64.deb")
	if err != nil {
		t.Fatal(err)
	}

	if !ok {
		t.Fatal("expected a known hash")
	}

	if h.Algo != "SHA256" || h.Hex != "3a2118df47bf3f04285649f0455c2fc6fe2dc7f0b237073038aa00af41f0d5f2" {
		t.Errorf("h = %+v", h)
	}

	// Different archive, same path: not known.
	if _, ok, _ := s.ExpectedHash(ctx, "archive.ubuntu.com", "pool/main/0/0ad/0ad_0.0.26-3_amd64.deb"); ok {
		t.Errorf("expected no hash known for a different archive")
	}
	// Unknown path within the same archive.
	if _, ok, _ := s.ExpectedHash(ctx, "deb.debian.org", "pool/main/z/zzz/zzz_1_amd64.deb"); ok {
		t.Errorf("expected no hash known for an unindexed path")
	}
}

// TestUpdateEntries_PathPrefixesAreSeparateArchives: archives on one host
// that differ only by path prefix (KDE Neon editions) list the same
// pool-relative Filename with different hashes; neither may see the other's.
func TestUpdateEntries_PathPrefixesAreSeparateArchives(t *testing.T) {
	ctx := t.Context()
	s := NewStore()

	const path = "pool/main/c/cantor/cantor_1_amd64.deb"

	for edition, hex := range map[string]string{"unstable": "aa", "release": "bb"} {
		s.UpdateEntries("neon.example/"+edition, []apt.IndexEntry{
			{Filename: path, Hashes: []apt.Hash{{Algo: "SHA256", Hex: hex}}},
		})
	}

	for edition, want := range map[string]string{"unstable": "aa", "release": "bb"} {
		h, ok, err := s.ExpectedHash(ctx, "neon.example/"+edition, path)
		if err != nil || !ok || h.Hex != want {
			t.Errorf("%s: got %+v ok=%v err=%v, want hash %s", edition, h, ok, err, want)
		}
	}

	// The bare host is a third, empty archive.
	if _, ok, _ := s.ExpectedHash(ctx, "neon.example", path); ok {
		t.Errorf("host-only archive id must not see any edition's hashes")
	}
}

func TestUpdateRelease(t *testing.T) {
	ctx := t.Context()

	f, err := os.Open("../../testdata/apt/debian/release-bookworm.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	rf, err := apt.ParseReleaseFile(f)
	if err != nil {
		t.Fatal(err)
	}

	s := NewStore()
	s.UpdateRelease("deb.debian.org", "bookworm", rf)

	h, ok, err := s.ExpectedHash(ctx, "deb.debian.org", "dists/bookworm/main/binary-amd64/Packages.xz")
	if err != nil {
		t.Fatal(err)
	}

	if !ok {
		t.Fatal("expected a known hash")
	}

	if h.Algo != "SHA256" || h.Hex != "9e0b5aabb2465b3d2e7a7fe27f9913846277833f7a2826e7767acccff5b588c5" {
		t.Errorf("h = %+v", h)
	}
}

// TestUpdateEntries_FirstKnownHashWins confirms pool paths follow
// docs/design/apt.md §4.2: a later fetch reporting a different hash
// for the same (supposedly immutable) Filename is a conflict, and the
// first-recorded hash is kept rather than silently overwritten.
func TestUpdateEntries_FirstKnownHashWins(t *testing.T) {
	ctx := t.Context()
	s := NewStore()
	s.UpdateEntries("deb.debian.org", []apt.IndexEntry{
		{Filename: "pool/main/a/apt/apt.deb", Hashes: []apt.Hash{{Algo: "SHA256", Hex: "first"}}},
	})
	s.UpdateEntries("deb.debian.org", []apt.IndexEntry{
		{Filename: "pool/main/a/apt/apt.deb", Hashes: []apt.Hash{{Algo: "SHA256", Hex: "conflicting"}}},
	})

	h, ok, _ := s.ExpectedHash(ctx, "deb.debian.org", "pool/main/a/apt/apt.deb")
	if !ok || h.Hex != "first" {
		t.Errorf("h = %+v, want the first-recorded Hex=first", h)
	}
}

// TestUpdateEntries_MergesNewAlgorithm confirms a later fetch that only
// adds a hash for an algorithm not seen before (no overlap to conflict on)
// is merged in rather than rejected.
func TestUpdateEntries_MergesNewAlgorithm(t *testing.T) {
	ctx := t.Context()
	s := NewStore()
	s.UpdateEntries("deb.debian.org", []apt.IndexEntry{
		{Filename: "pool/main/a/apt/apt.deb", Hashes: []apt.Hash{{Algo: "SHA256", Hex: "same"}}},
	})
	s.UpdateEntries("deb.debian.org", []apt.IndexEntry{
		{Filename: "pool/main/a/apt/apt.deb", Hashes: []apt.Hash{
			{Algo: "SHA256", Hex: "same"},
			{Algo: "SHA512", Hex: "bigger"},
		}},
	})

	h, ok, _ := s.ExpectedHash(ctx, "deb.debian.org", "pool/main/a/apt/apt.deb")
	if !ok || h.Algo != "SHA512" || h.Hex != "bigger" {
		t.Errorf("h = %+v, want the merged-in stronger SHA512 hash", h)
	}
}
