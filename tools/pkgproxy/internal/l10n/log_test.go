// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package l10n_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"gitlab.com/zygoon/go-i18n"
	"golang.org/x/text/language"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// newTestLogger returns a logger translating for the locale carried by
// ctx, writing timestamp-free text lines to buf.
func newTestLogger(ctx context.Context, buf *bytes.Buffer) *slog.Logger {
	text := slog.NewTextHandler(buf, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}

			return a
		},
	})

	return slog.New(l10n.NewLogHandler(ctx, text))
}

func TestLogHandler_TranslatesMessageAndErrors(t *testing.T) {
	var buf bytes.Buffer

	ctx := i18n.WithLocale(t.Context(), language.Polish)
	logger := newTestLogger(ctx, &buf)

	logger.Error("cannot open cache directory", "dir", "/var/cache/pkgproxy", "error", l10n.D.Errorf("empty cache key"))

	want := `level=ERROR msg="nie można otworzyć katalogu pamięci podręcznej" dir=/var/cache/pkgproxy error="pusty klucz pamięci podręcznej"` + "\n"
	if got := buf.String(); got != want {
		t.Errorf("log line =\n%s\nwant\n%s", got, want)
	}
}

func TestLogHandler_WithAttrsAndGroups(t *testing.T) {
	var buf bytes.Buffer

	ctx := i18n.WithLocale(t.Context(), language.Polish)
	logger := newTestLogger(ctx, &buf).With("error", l10n.D.Errorf("empty cache key"))

	logger.Warn("shutting down", slog.Group("detail", "error", l10n.D.Errorf("empty cache key")))

	out := buf.String()
	for _, want := range []string{`msg=zamykanie`, `error="pusty klucz pamięci podręcznej"`, `detail.error="pusty klucz pamięci podręcznej"`} {
		if !strings.Contains(out, want) {
			t.Errorf("log line missing %s; got:\n%s", want, out)
		}
	}
}

func TestLogHandler_RecordContextLocaleWins(t *testing.T) {
	var buf bytes.Buffer

	logger := newTestLogger(t.Context(), &buf)

	logger.InfoContext(i18n.WithLocale(t.Context(), language.Polish), "shutting down")

	if got := buf.String(); !strings.Contains(got, "msg=zamykanie") {
		t.Errorf("log line = %q, want the Polish message", got)
	}
}

func TestLogHandler_UnknownMessagePassesThrough(t *testing.T) {
	var buf bytes.Buffer

	ctx := i18n.WithLocale(t.Context(), language.Polish)
	logger := newTestLogger(ctx, &buf)

	logger.Info("not in the catalog", "n", 3)

	if got, want := buf.String(), `level=INFO msg="not in the catalog" n=3`+"\n"; got != want {
		t.Errorf("log line = %q, want %q", got, want)
	}
}
