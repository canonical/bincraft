// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package l10n

import (
	"testing"

	"golang.org/x/text/language"
)

func TestAcceptLanguage(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   language.Tag
	}{
		{"", language.English},
		{"pl", language.Polish},
		{"pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7", language.Polish},
		{"en-US,en;q=0.9,pl;q=0.8", language.English},
		{"de-DE,de;q=0.9", language.English},
		{"de;q=0.9,pl;q=0.5", language.Polish},
		{"*", language.English},
		{"not a language;;;", language.English},
	} {
		if got := AcceptLanguage(tc.header); got != tc.want {
			t.Errorf("AcceptLanguage(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}
