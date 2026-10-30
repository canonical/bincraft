// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package apt

import (
	"os"
	"strings"
	"testing"
	"time"
)

// These fixtures are trimmed excerpts of real Release files fetched from
// deb.debian.org and archive.ubuntu.com (see testdata/apt/README).

func TestParseReleaseFile_Debian(t *testing.T) {
	f, err := os.Open("../../testdata/apt/debian/release-bookworm.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	rf, err := ParseReleaseFile(f)
	if err != nil {
		t.Fatalf("ParseReleaseFile: %v", err)
	}

	if rf.Suite != "oldstable" {
		t.Errorf("Suite = %q, want %q", rf.Suite, "oldstable")
	}

	if rf.Codename != "bookworm" {
		t.Errorf("Codename = %q, want %q", rf.Codename, "bookworm")
	}

	if !rf.AcquireByHash {
		t.Errorf("AcquireByHash = false, want true")
	}

	wantDate := time.Date(2026, 7, 11, 10, 16, 37, 0, time.UTC)
	if !rf.Date.Equal(wantDate) {
		t.Errorf("Date = %v, want %v", rf.Date, wantDate)
	}

	if rf.ValidUntil != nil {
		t.Errorf("ValidUntil = %v, want nil", rf.ValidUntil)
	}

	hashes, ok := rf.Entries["main/binary-amd64/Packages.xz"]
	if !ok {
		t.Fatalf("no entry for main/binary-amd64/Packages.xz")
	}

	strongest, ok := Strongest(hashes)
	if !ok {
		t.Fatalf("no hashes for main/binary-amd64/Packages.xz")
	}

	if strongest.Algo != "SHA256" {
		t.Errorf("strongest algo = %q, want SHA256", strongest.Algo)
	}

	if strongest.Hex != "9e0b5aabb2465b3d2e7a7fe27f9913846277833f7a2826e7767acccff5b588c5" {
		t.Errorf("strongest hex = %q", strongest.Hex)
	}

	md5, ok := rf.Entries["main/binary-amd64/Packages"]
	if !ok {
		t.Fatalf("no entry for main/binary-amd64/Packages")
	}

	if len(md5) != 2 {
		t.Fatalf("main/binary-amd64/Packages has %d hashes, want 2 (MD5Sum + SHA256)", len(md5))
	}
}

func TestParseReleaseFile_Ubuntu(t *testing.T) {
	f, err := os.Open("../../testdata/apt/ubuntu/release-noble.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	rf, err := ParseReleaseFile(f)
	if err != nil {
		t.Fatalf("ParseReleaseFile: %v", err)
	}

	if rf.Suite != "noble" {
		t.Errorf("Suite = %q, want %q", rf.Suite, "noble")
	}

	if rf.Codename != "noble" {
		t.Errorf("Codename = %q, want %q", rf.Codename, "noble")
	}

	if !rf.AcquireByHash {
		t.Errorf("AcquireByHash = false, want true")
	}

	hashes, ok := rf.Entries["main/source/Sources.xz"]
	if !ok {
		t.Fatalf("no entry for main/source/Sources.xz")
	}

	strongest, _ := Strongest(hashes)
	if strongest.Algo != "SHA256" || strongest.Hex != "4f8e45d8f84dd2a6b7ce87695c70336114b9e96e6fd6db066c115f758e39308e" {
		t.Errorf("strongest = %+v", strongest)
	}
}

// TestParseReleaseFile_InRelease confirms InRelease (OpenPGP clearsigned)
// files parse the same way as plain Release files. This is the form apt
// actually fetches by default (Acquire::By-Hash prefers InRelease over
// Release+Release.gpg), so this is not a hypothetical: without clearsign
// stripping, every real request populates zero index entries.
func TestParseReleaseFile_InRelease(t *testing.T) {
	f, err := os.Open("../../testdata/apt/debian/inrelease-bookworm.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	rf, err := ParseReleaseFile(f)
	if err != nil {
		t.Fatalf("ParseReleaseFile: %v", err)
	}

	if rf.Codename != "bookworm" {
		t.Errorf("Codename = %q, want %q", rf.Codename, "bookworm")
	}

	hashes, ok := rf.Entries["main/binary-amd64/Packages.xz"]
	if !ok {
		t.Fatalf("no entry for main/binary-amd64/Packages.xz")
	}

	strongest, _ := Strongest(hashes)
	if strongest.Hex != "9e0b5aabb2465b3d2e7a7fe27f9913846277833f7a2826e7767acccff5b588c5" {
		t.Errorf("strongest hex = %q", strongest.Hex)
	}
}

func TestParseReleaseFile_InRelease_Ubuntu(t *testing.T) {
	f, err := os.Open("../../testdata/apt/ubuntu/inrelease-noble.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	rf, err := ParseReleaseFile(f)
	if err != nil {
		t.Fatalf("ParseReleaseFile: %v", err)
	}

	if rf.Codename != "noble" {
		t.Errorf("Codename = %q, want %q", rf.Codename, "noble")
	}

	hashes, ok := rf.Entries["main/source/Sources.xz"]
	if !ok {
		t.Fatalf("no entry for main/source/Sources.xz")
	}

	strongest, _ := Strongest(hashes)
	if strongest.Hex != "4f8e45d8f84dd2a6b7ce87695c70336114b9e96e6fd6db066c115f758e39308e" {
		t.Errorf("strongest hex = %q", strongest.Hex)
	}
}

// TestParseReleaseFile_PlainReleaseUnaffected confirms a plain (unsigned)
// Release file — which doesn't start with the clearsign marker — is passed
// through stripClearsign unchanged.
func TestParseReleaseFile_PlainReleaseUnaffected(t *testing.T) {
	f, err := os.Open("../../testdata/apt/debian/release-bookworm.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	rf, err := ParseReleaseFile(f)
	if err != nil {
		t.Fatalf("ParseReleaseFile: %v", err)
	}

	if rf.Codename != "bookworm" {
		t.Errorf("Codename = %q, want %q", rf.Codename, "bookworm")
	}
}

func TestParseReleaseFile_Empty(t *testing.T) {
	_, err := ParseReleaseFile(strings.NewReader(""))
	if err == nil {
		t.Fatal("expected error for empty Release file")
	}
}

// TestParseReleaseFile_UnparseableDateKeepsHashes confirms an unparseable
// Date doesn't cost us the hash-list fields — those are what pool/index
// hash verification actually depends on; Date isn't consumed anywhere
// else, so failing the whole parse over it would silently disable
// verification for a perfectly good file.
func TestParseReleaseFile_UnparseableDateKeepsHashes(t *testing.T) {
	rf, err := ParseReleaseFile(strings.NewReader(`Suite: bookworm
Codename: bookworm
Date: not-a-real-date
SHA256:
 9e0b5aabb2465b3d2e7a7fe27f9913846277833f7a2826e7767acccff5b588c5  8790396 main/binary-amd64/Packages.xz
`))
	if err != nil {
		t.Fatalf("ParseReleaseFile: %v", err)
	}

	if !rf.Date.IsZero() {
		t.Errorf("Date = %v, want zero value for an unparseable Date field", rf.Date)
	}

	hashes, ok := rf.Entries["main/binary-amd64/Packages.xz"]
	if !ok {
		t.Fatal("expected the hash entry to survive an unparseable Date field")
	}

	if len(hashes) != 1 || hashes[0].Hex != "9e0b5aabb2465b3d2e7a7fe27f9913846277833f7a2826e7767acccff5b588c5" {
		t.Errorf("hashes = %+v", hashes)
	}
}
