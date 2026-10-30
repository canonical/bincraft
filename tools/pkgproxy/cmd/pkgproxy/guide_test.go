// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"gitlab.com/zygoon/go-i18n"
	"golang.org/x/text/language"
)

func TestGuide_Layout(t *testing.T) {
	g := &guide{}
	g.para("first paragraph")
	g.code("cmd one", "cmd two")
	g.section()
	g.para("second section")
	g.code("key:\n  nested: value\n\nafter blank")

	want := "first paragraph\n" +
		"\n" +
		"    cmd one\n" +
		"    cmd two\n" +
		"\n" +
		"\n" +
		"second section\n" +
		"\n" +
		"    key:\n" +
		"      nested: value\n" +
		"\n" +
		"    after blank\n" +
		"\n"

	if got := g.String(); got != want {
		t.Errorf("guide =\n%q\nwant\n%q", got, want)
	}
}

func TestGuide_LeadingSectionAddsNoBlankLine(t *testing.T) {
	g := &guide{}
	g.section()
	g.para("text")

	if got, want := g.String(), "text\n\n"; got != want {
		t.Errorf("guide = %q, want %q", got, want)
	}
}

func TestWrapText(t *testing.T) {
	for _, tt := range []struct {
		name  string
		text  string
		width int
		want  []string
	}{
		{name: "fits", text: "a b c", width: 10, want: []string{"a b c"}},
		{name: "wraps at spaces", text: "aaa bbb ccc", width: 7, want: []string{"aaa bbb", "ccc"}},
		{name: "long word on its own line", text: "a http://example.org/long b", width: 5, want: []string{"a", "http://example.org/long", "b"}},
		{name: "counts runes not bytes", text: "żółć żółć", width: 9, want: []string{"żółć żółć"}},
		{name: "keeps hard breaks", text: "one\ntwo", width: 20, want: []string{"one", "two"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := wrapText(tt.text, tt.width)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("wrapText(%q, %d) = %q, want %q", tt.text, tt.width, got, tt.want)
			}
		})
	}
}

// TestAptGuide_Polish checks that prose is translated while the
// configuration line stays verbatim, and that no rendered prose line
// exceeds guideWidth.
func TestAptGuide_Polish(t *testing.T) {
	ctx := i18n.WithLocale(t.Context(), language.Polish)
	out := aptGuide(ctx, "http://cache.internal:3142", false).String()

	for _, want := range []string{
		"Aby zapisywać pakiety apt w pamięci podręcznej pkgproxy",
		"    " + `Acquire::http::Proxy "http://cache.internal:3142";`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q; got:\n%s", want, out)
		}
	}

	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, guideIndent) && len([]rune(line)) > guideWidth {
			t.Errorf("prose line longer than %d runes: %q", guideWidth, line)
		}
	}
}
