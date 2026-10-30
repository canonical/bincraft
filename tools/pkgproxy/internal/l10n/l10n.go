// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package l10n owns pkgproxy's translation catalog: the .po files behind
// an embed.FS, registered under D at init so every package in this module
// translates through D.Tr/D.TrN/... once main sets a locale on the
// context (see cmd/pkgproxy/main.go).
//
// The catalog is maintained with the go-i18n tool
// (gitlab.com/zygoon/go-i18n/cmd/i18n): scan and merge run against this
// directory at development time only.
package l10n

import (
	"embed"
	"io/fs"
	"strings"
	"sync"

	"gitlab.com/zygoon/go-i18n"
	"golang.org/x/text/language"
)

//go:embed po
var poFS embed.FS

// D is pkgproxy's translation domain, following the convention that a
// module's domain is its module path.
const D i18n.Domain = "gitlab.com/zygoon/pkgproxy"

func init() { i18n.Register(D, poFS) }

// sourceLanguage is the language msgids are written in: what a client gets
// when none of the languages it accepts has a catalog.
var sourceLanguage = language.English

// languages lists sourceLanguage followed by every language with a
// catalog in po, and matcher matches against them, both built on first
// use.
var (
	languages = sync.OnceValue(func() []language.Tag {
		tags := []language.Tag{sourceLanguage}

		entries, _ := fs.ReadDir(poFS, "po")
		for _, e := range entries {
			name, ok := strings.CutSuffix(e.Name(), ".po")
			if !ok {
				continue
			}

			if tag, err := language.Parse(name); err == nil {
				tags = append(tags, tag)
			}
		}

		return tags
	})
	matcher = sync.OnceValue(func() language.Matcher { return language.NewMatcher(languages()) })
)

// AcceptLanguage returns the locale to answer an HTTP request in, given
// its Accept-Language header: the best match among the languages D has a
// catalog for, or English when there is none (including an empty or
// malformed header).
func AcceptLanguage(header string) language.Tag {
	prefs, _, err := language.ParseAcceptLanguage(header)
	if err != nil || len(prefs) == 0 {
		return sourceLanguage
	}

	_, idx, conf := matcher().Match(prefs...)
	if conf == language.No {
		return sourceLanguage
	}

	return languages()[idx]
}
