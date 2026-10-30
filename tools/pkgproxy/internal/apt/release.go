// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package apt

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// releaseDateLayout matches the Date/Valid-Until format used by real
// Debian and Ubuntu Release files, e.g. "Sat, 11 Jul 2026 10:16:37 UTC".
const releaseDateLayout = "Mon, 02 Jan 2006 15:04:05 MST"

// hashFieldNames are the hash-list fields a Release file may carry.
var hashFieldNames = []string{AlgoMD5Sum, AlgoSHA1, AlgoSHA256, AlgoSHA512}

const (
	clearsignBegin     = "-----BEGIN PGP SIGNED MESSAGE-----"
	clearsignSignature = "-----BEGIN PGP SIGNATURE-----"
)

// stripClearsign returns the inner content of an OpenPGP clearsigned
// message (RFC 4880 §7), reversing the dash-escaping applied to the signed
// text. If data isn't clearsigned — a plain Release file, as opposed to
// InRelease — it is returned unchanged. The signature itself is discarded
// unverified: apt is the layer responsible for verifying repository
// signatures (docs/design.md §1 non-goals); our only obligation is to read
// the hashes the signed text carries.
func stripClearsign(data []byte) []byte {
	text := string(data)
	if !strings.HasPrefix(text, clearsignBegin) {
		return data
	}

	lines := strings.Split(text, "\n")

	// Skip armor headers (e.g. "Hash: SHA256") up to the blank line
	// separating them from the signed content.
	i := 1
	for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
		i++
	}

	i++ // the blank line itself

	var out []string

	for ; i < len(lines); i++ {
		if lines[i] == clearsignSignature {
			break
		}

		out = append(out, strings.TrimPrefix(lines[i], "- "))
	}

	return []byte(strings.Join(out, "\n"))
}

// ParseReleaseFile parses a Release or InRelease file. InRelease's OpenPGP
// clearsign armor is stripped (not verified — see stripClearsign) so both
// forms parse the same way.
func ParseReleaseFile(r io.Reader) (*ReleaseFile, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}

	data = stripClearsign(data)

	stanzas, err := parseStanzas(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	if len(stanzas) == 0 {
		return nil, l10n.D.Errorf("the Release file is empty")
	}

	s := stanzas[0]

	rf := &ReleaseFile{
		Entries: map[string][]Hash{},
	}
	rf.Suite, _ = s.get("Suite")
	rf.Codename, _ = s.get("Codename")

	// Date/Valid-Until are best-effort: a format we don't recognize (a
	// nonstandard zone offset, a locale variant, a future format tweak)
	// leaves the field at its zero value rather than failing the whole
	// parse — these two fields aren't load-bearing for anything else in
	// ReleaseFile, and the hash-list fields below are what pool/index
	// hash verification actually depends on, so a date we can't parse
	// shouldn't cost us the hashes we could otherwise read from a
	// perfectly good file.
	if v, ok := s.get("Date"); ok {
		if t, err := time.Parse(releaseDateLayout, v); err == nil {
			rf.Date = t
		}
	}

	if v, ok := s.get("Valid-Until"); ok {
		if t, err := time.Parse(releaseDateLayout, v); err == nil {
			rf.ValidUntil = &t
		}
	}

	if v, ok := s.get("Acquire-By-Hash"); ok {
		rf.AcquireByHash = strings.EqualFold(strings.TrimSpace(v), "yes")
	}

	for _, algo := range hashFieldNames {
		v, ok := s.get(algo)
		if !ok {
			continue
		}

		for line := range strings.SplitSeq(v, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}

			fields := strings.Fields(line)
			if len(fields) != 3 {
				return nil, l10n.D.Errorf("malformed %s line in the Release file: %q", algo, line)
			}

			hex, _, path := fields[0], fields[1], fields[2]

			if _, err := strconv.ParseInt(fields[1], 10, 64); err != nil {
				return nil, l10n.D.Errorf("malformed size in the Release file's %s line %q: %w", algo, line, err)
			}

			rf.Entries[path] = append(rf.Entries[path], Hash{Algo: algo, Hex: hex})
		}
	}

	return rf, nil
}
