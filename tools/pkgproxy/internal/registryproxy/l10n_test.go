// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"errors"
	"testing"

	"gitlab.com/zygoon/go-i18n"
	"golang.org/x/text/language"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// TestErrors_Localize checks that sentinel errors built with l10n.D.Errorf
// keep their errors.Is identity and English Error() text, while rendering
// translated, wrapped chain included, for a Polish locale.
func TestErrors_Localize(t *testing.T) {
	err := detailed(errDenied, "library/nonexistent")

	if !errors.Is(err, errDenied) || !errors.Is(err, errUnknown) {
		t.Fatalf("errors.Is lost the sentinel chain of %v", err)
	}

	if got, want := err.Error(), "not served by the upstream registry: access denied: library/nonexistent"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}

	ctx := i18n.WithLocale(t.Context(), language.Polish)
	if got, want := l10n.D.LocalizedError(ctx, err), "niedostępne w rejestrze nadrzędnym: odmowa dostępu: library/nonexistent"; got != want {
		t.Errorf("LocalizedError() = %q, want %q", got, want)
	}
}
