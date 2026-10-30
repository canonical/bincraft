// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package apt

import "time"

// Algorithm names as they appear in Hash.Algo. AlgoMD5Sum is apt's own
// field-name spelling for the historical "Files" checksum (see
// sourcesChecksumFields in index.go); AlgoMD5 is a bare MD5 as produced
// elsewhere (e.g. proxy.go's own hash verification).
const (
	AlgoMD5Sum = "MD5Sum"
	AlgoMD5    = "MD5"
	AlgoSHA1   = "SHA1"
	AlgoSHA256 = "SHA256"
	AlgoSHA512 = "SHA512"
)

// Hash is one checksum of a file, as published in a Release, Packages, or
// Sources stanza.
type Hash struct {
	Algo string // AlgoSHA512, AlgoSHA256, AlgoSHA1, or AlgoMD5Sum
	Hex  string
}

// hashStrength ranks algorithms so callers can pick the strongest known
// hash for a given file; higher is stronger.
var hashStrength = map[string]int{
	AlgoMD5Sum: 0,
	AlgoMD5:    0,
	AlgoSHA1:   1,
	AlgoSHA256: 2,
	AlgoSHA512: 3,
}

// Strongest returns the strongest hash in hs, or the zero Hash and false if
// hs is empty.
func Strongest(hs []Hash) (Hash, bool) {
	if len(hs) == 0 {
		return Hash{}, false
	}

	best := hs[0]
	for _, h := range hs[1:] {
		if hashStrength[h.Algo] > hashStrength[best.Algo] {
			best = h
		}
	}

	return best, true
}

// ReleaseFile is the subset of Release/InRelease fields the proxy acts on.
type ReleaseFile struct {
	Suite         string
	Codename      string
	Date          time.Time
	ValidUntil    *time.Time
	AcquireByHash bool
	// Entries maps a path relative to the suite directory (e.g.
	// "main/binary-amd64/Packages.xz") to its known hashes, collected
	// from all hash-list fields (MD5Sum, SHA1, SHA256, SHA512) present.
	Entries map[string][]Hash
}

// IndexEntry is one file's caching-relevant fields, extracted from a
// Packages or Sources stanza.
type IndexEntry struct {
	// Filename is the path relative to the archive root, e.g.
	// "pool/main/a/apt/apt_2.6.1_amd64.deb".
	Filename string
	Size     int64
	Hashes   []Hash // at least one hash expected
}
