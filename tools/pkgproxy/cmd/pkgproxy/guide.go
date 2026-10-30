// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"unicode/utf8"
)

// guideWidth is the column prose paragraphs are wrapped at.
const guideWidth = 74

// guideIndent prefixes every line of a code block.
const guideIndent = "    "

// guideBlockKind tells the blocks of a guide apart.
type guideBlockKind int

const (
	guidePara guideBlockKind = iota
	guideCode
	guideSection
)

// guideBlock is one paragraph, one code block, or a section break.
type guideBlock struct {
	kind  guideBlockKind
	text  string
	lines []string
}

// guide is the human-readable setup guidance printed by a TTY run of a
// "pkgproxyctl setup" subcommand, and by the daemon's startup banner:
// translated prose paragraphs interleaved with verbatim blocks of
// commands or configuration, computed from the actual addresses and
// paths. Keeping the two apart means a translator only ever sees prose,
// never a shell command, a config snippet or a path, and a change to a
// printed command never invalidates a translation. Prose is passed in
// already translated and is reflowed to guideWidth columns, so message
// ids are plain unwrapped sentences and translations need no manual line
// breaking either.
type guide struct {
	blocks []guideBlock
}

// para appends a paragraph of already translated prose.
func (g *guide) para(text string) {
	g.blocks = append(g.blocks, guideBlock{kind: guidePara, text: text})
}

// code appends a block of verbatim lines, each indented by guideIndent.
// The lines are never translated or reflowed; a line holding several
// lines of its own (such as a YAML document) is split on newlines first.
func (g *guide) code(lines ...string) {
	var split []string

	for _, line := range lines {
		split = append(split, strings.Split(line, "\n")...)
	}

	g.blocks = append(g.blocks, guideBlock{kind: guideCode, lines: split})
}

// section marks the start of a new section: the next block is separated
// from the previous one by two blank lines instead of one.
func (g *guide) section() {
	g.blocks = append(g.blocks, guideBlock{kind: guideSection})
}

// String renders the guide: blocks separated by a blank line (two at a
// section break), and a trailing blank line after the last one.
func (g *guide) String() string {
	var sb strings.Builder

	for i, b := range g.blocks {
		switch b.kind {
		case guideSection:
			if i > 0 {
				sb.WriteString("\n")
			}

			continue
		case guidePara:
			for _, line := range wrapText(b.text, guideWidth) {
				sb.WriteString(line)
				sb.WriteString("\n")
			}
		case guideCode:
			for _, line := range b.lines {
				if line != "" {
					sb.WriteString(guideIndent)
					sb.WriteString(line)
				}

				sb.WriteString("\n")
			}
		}

		sb.WriteString("\n")
	}

	return sb.String()
}

// WriteTo writes the rendered guide to w.
func (g *guide) WriteTo(w io.Writer) (int64, error) {
	n, err := io.WriteString(w, g.String())

	return int64(n), err
}

// wrapText reflows text into lines of at most width runes, breaking only
// at spaces; a single word longer than width (a URL, say) gets a line of
// its own. Newlines in text are kept as hard line breaks.
func wrapText(text string, width int) []string {
	var lines []string

	for _, hard := range strings.Split(text, "\n") {
		var (
			line    strings.Builder
			lineLen int
		)

		for _, word := range strings.Fields(hard) {
			wordLen := utf8.RuneCountInString(word)

			if lineLen > 0 && lineLen+1+wordLen > width {
				lines = append(lines, line.String())
				line.Reset()

				lineLen = 0
			}

			if lineLen > 0 {
				line.WriteString(" ")

				lineLen++
			}

			line.WriteString(word)

			lineLen += wordLen
		}

		lines = append(lines, line.String())
	}

	return lines
}
