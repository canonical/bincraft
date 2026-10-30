// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package l10n

import (
	"context"
	"log/slog"

	"gitlab.com/zygoon/go-i18n"
)

// logHandler is the slog.Handler behind NewLogHandler.
type logHandler struct {
	ctx  context.Context
	next slog.Handler
}

// NewLogHandler returns a slog.Handler that translates each record's
// message as a msgid in D, and renders every error-valued attribute
// through D.LocalizedError, before passing the record on to next.
// Attribute keys and all other values are left alone, so log lines keep
// the same machine-readable shape in every locale.
//
// The locale is taken from the context a record is logged with when that
// carries one, and from ctx (normally the daemon's base context, see
// cmd/pkgproxy/main.go) otherwise. Translation degrades to the source
// text for a message missing from the catalog, as everywhere else.
//
// The i18n scan tool only extracts text passed to a translation call, so
// a log message reaches the catalog by being wrapped in
// i18n.MarkForTranslation where it is handed to the logger:
//
//	logger.Error(i18n.MarkForTranslation("cannot open cache directory"), ...)
func NewLogHandler(ctx context.Context, next slog.Handler) slog.Handler {
	return &logHandler{ctx: ctx, next: next}
}

func (h *logHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *logHandler) Handle(ctx context.Context, r slog.Record) error {
	lctx := h.ctx
	if _, ok := i18n.LocaleFromContext(ctx); ok {
		lctx = ctx
	}

	out := slog.NewRecord(r.Time, r.Level, trLogMessage(lctx, r.Message), r.PC)

	r.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(localizeAttr(lctx, a))

		return true
	})

	return h.next.Handle(ctx, out)
}

func (h *logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	localized := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		localized[i] = localizeAttr(h.ctx, a)
	}

	return &logHandler{ctx: h.ctx, next: h.next.WithAttrs(localized)}
}

func (h *logHandler) WithGroup(name string) slog.Handler {
	return &logHandler{ctx: h.ctx, next: h.next.WithGroup(name)}
}

// trLogMessage translates a log message. The message is only known at run
// time, so the scan tool cannot extract it here; call sites mark their
// messages with i18n.MarkForTranslation instead (see NewLogHandler).
func trLogMessage(ctx context.Context, msg string) string {
	return D.Tr(ctx, msg)
}

// localizeAttr replaces an error value in a, or anywhere in a group a
// holds, with its localized rendering.
func localizeAttr(ctx context.Context, a slog.Attr) slog.Attr {
	v := a.Value.Resolve()

	switch v.Kind() {
	case slog.KindGroup:
		group := v.Group()
		localized := make([]any, len(group))

		for i, ga := range group {
			localized[i] = localizeAttr(ctx, ga)
		}

		return slog.Group(a.Key, localized...)
	case slog.KindAny:
		if err, ok := v.Any().(error); ok && err != nil {
			return slog.String(a.Key, D.LocalizedError(ctx, err))
		}
	}

	return slog.Attr{Key: a.Key, Value: v}
}
