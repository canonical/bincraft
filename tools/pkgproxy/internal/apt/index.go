// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package apt

import (
	"io"
	"sort"
	"strconv"
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// packagesHashFields maps a Packages-stanza field name to its algorithm.
var packagesHashFields = map[string]string{
	"MD5sum": AlgoMD5Sum,
	"SHA1":   AlgoSHA1,
	"SHA256": AlgoSHA256,
	"SHA512": AlgoSHA512,
}

// ParsePackagesIndex parses a Packages file (binary package index): one
// IndexEntry per stanza, describing the .deb it points at.
func ParsePackagesIndex(r io.Reader) ([]IndexEntry, error) {
	stanzas, err := parseStanzas(r)
	if err != nil {
		return nil, err
	}

	entries := make([]IndexEntry, 0, len(stanzas))

	for _, s := range stanzas {
		filename, ok := s.get("Filename")
		if !ok {
			return nil, l10n.D.Errorf("a Packages entry has no Filename field")
		}

		e := IndexEntry{Filename: filename}

		if v, ok := s.get("Size"); ok {
			size, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return nil, l10n.D.Errorf("malformed Size of %s: %w", filename, err)
			}

			e.Size = size
		}

		for field, algo := range packagesHashFields {
			v, ok := s.get(field)
			if !ok {
				continue
			}

			e.Hashes = append(e.Hashes, Hash{Algo: algo, Hex: strings.TrimSpace(v)})
		}

		entries = append(entries, e)
	}

	return entries, nil
}

// sourcesChecksumFields maps a Sources-stanza field name to its algorithm.
// "Files" is MD5 despite the generic name (historical Debian control-file
// naming); Checksums-Sha* fields were added later alongside it.
var sourcesChecksumFields = map[string]string{
	"Files":            AlgoMD5Sum,
	"Checksums-Sha1":   AlgoSHA1,
	"Checksums-Sha256": AlgoSHA256,
	"Checksums-Sha512": AlgoSHA512,
}

// ParseSourcesIndex parses a Sources file (source package index). Each
// stanza lists a source package's files (.dsc, .orig.tar.*, .debian.tar.*)
// across a "Files" (MD5) and one or more "Checksums-Sha*" fields; this
// produces one IndexEntry per file, with hashes merged by filename.
func ParseSourcesIndex(r io.Reader) ([]IndexEntry, error) {
	stanzas, err := parseStanzas(r)
	if err != nil {
		return nil, err
	}

	var entries []IndexEntry

	for _, s := range stanzas {
		dir, ok := s.get("Directory")
		if !ok {
			return nil, l10n.D.Errorf("a Sources entry has no Directory field")
		}

		type fileInfo struct {
			size   int64
			hashes []Hash
		}

		files := map[string]*fileInfo{}

		for field, algo := range sourcesChecksumFields {
			v, ok := s.get(field)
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
					return nil, l10n.D.Errorf("malformed %s line in the Sources entry for %s: %q", field, dir, line)
				}

				hex, sizeStr, name := fields[0], fields[1], fields[2]

				size, err := strconv.ParseInt(sizeStr, 10, 64)
				if err != nil {
					return nil, l10n.D.Errorf("malformed size in the %s line for %s: %w", field, dir, err)
				}

				fi, ok := files[name]
				if !ok {
					fi = &fileInfo{size: size}
					files[name] = fi
				}

				fi.hashes = append(fi.hashes, Hash{Algo: algo, Hex: hex})
			}
		}

		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}

		sort.Strings(names)

		for _, name := range names {
			fi := files[name]
			entries = append(entries, IndexEntry{
				Filename: dir + "/" + name,
				Size:     fi.size,
				Hashes:   fi.hashes,
			})
		}
	}

	return entries, nil
}
