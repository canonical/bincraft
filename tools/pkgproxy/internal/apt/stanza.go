// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package apt parses the subset of Debian archive metadata (Release,
// Packages, Sources) that the proxy needs to act on. It does not attempt to
// be a general-purpose Debian control-file library.
package apt

import (
	"bufio"
	"io"
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// stanza is one RFC2822-style block: an ordered list of fields, each with
// its unfolded value (continuation lines joined by "\n", leading
// whitespace of each continuation line stripped).
type stanza struct {
	order  []string
	values map[string]string
}

func (s *stanza) get(key string) (string, bool) {
	v, ok := s.values[key]
	return v, ok
}

// parseStanzas splits r into blank-line-separated stanzas and unfolds
// continuation lines within each. It does not interpret field values.
func parseStanzas(r io.Reader) ([]*stanza, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)

	var stanzas []*stanza

	cur := &stanza{values: map[string]string{}}

	var lastKey string

	empty := true

	flush := func() {
		if !empty {
			stanzas = append(stanzas, cur)
		}

		cur = &stanza{values: map[string]string{}}
		lastKey = ""
		empty = true
	}

	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}

		if line[0] == ' ' || line[0] == '\t' {
			if lastKey == "" {
				return nil, l10n.D.Errorf("continuation line with no field before it: %q", line)
			}

			cont := strings.TrimPrefix(line, " ")
			cur.values[lastKey] += "\n" + cont

			continue
		}

		key, val, ok := strings.Cut(line, ":")
		if !ok {
			return nil, l10n.D.Errorf("malformed field line: %q", line)
		}

		val = strings.TrimPrefix(val, " ")

		cur.order = append(cur.order, key)
		cur.values[key] = val
		lastKey = key
		empty = false
	}

	if err := sc.Err(); err != nil {
		return nil, err
	}

	flush()

	return stanzas, nil
}
