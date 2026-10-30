// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package idletimeout fails an upstream HTTP request that stops making
// progress (gitlab.com/zygoon/pkgproxy#26).
//
// http.DefaultTransport bounds dialing and the TLS handshake, but not the
// wait for response headers or for body bytes. pkgproxy's background
// downloads are detached from any client, so a connection that goes silent
// would keep its download open forever, and every later request for the
// object would join it and wait too.
//
// The bound is on inactivity, not on total time: a large download from a
// slow mirror legitimately takes longer than any useful total cap. And only
// time spent waiting on the upstream counts — while the response headers
// are awaited, and inside each Body.Read — never the time between reads,
// so a caller that is slow to consume what it read (writing it to a slow
// client, say) never cancels a healthy upstream.
package idletimeout

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// ErrStalled is wrapped by the error of a request whose upstream made no
// progress for the Transport's Timeout.
var ErrStalled = l10n.D.Errorf("cannot fetch from upstream: no progress")

// Transport is an http.RoundTripper that cancels a request once the
// upstream has made no progress for Timeout.
type Transport struct {
	// Base performs the requests. Nil means http.DefaultTransport.
	Base http.RoundTripper
	// Timeout is how long the upstream may make no progress. Zero or
	// less disables the check.
	Timeout time.Duration
}

func (t *Transport) base() http.RoundTripper {
	if t.Base != nil {
		return t.Base
	}

	return http.DefaultTransport
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.Timeout <= 0 {
		return t.base().RoundTrip(req)
	}

	ctx, cancel := context.WithCancelCause(req.Context())
	stalled := l10n.D.Errorf("%w for %v", ErrStalled, t.Timeout)
	timer := time.AfterFunc(t.Timeout, func() { cancel(stalled) })

	resp, err := t.base().RoundTrip(req.WithContext(ctx))

	timer.Stop()

	if err != nil {
		err = causeOr(ctx, err)

		cancel(nil)

		return nil, err
	}

	resp.Body = &body{rc: resp.Body, ctx: ctx, cancel: cancel, timer: timer, timeout: t.Timeout}

	return resp, nil
}

// CloseIdleConnections closes Base's idle connections, if it keeps any, so
// that http.Client.CloseIdleConnections still reaches them.
func (t *Transport) CloseIdleConnections() {
	type closeIdler interface{ CloseIdleConnections() }

	if ci, ok := t.base().(closeIdler); ok {
		ci.CloseIdleConnections()
	}
}

// causeOr returns ctx's cancellation cause in place of err if the request
// was cancelled for making no progress.
func causeOr(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); errors.Is(cause, ErrStalled) {
		return cause
	}

	return err
}

// body runs the inactivity timer only while a Read waits on the upstream.
type body struct {
	rc      io.ReadCloser
	ctx     context.Context
	cancel  context.CancelCauseFunc
	timer   *time.Timer
	timeout time.Duration
}

func (b *body) Read(p []byte) (int, error) {
	b.timer.Reset(b.timeout)
	n, err := b.rc.Read(p)
	b.timer.Stop()

	if err != nil {
		err = causeOr(b.ctx, err)
	}

	return n, err
}

func (b *body) Close() error {
	b.timer.Stop()
	err := b.rc.Close()
	b.cancel(nil)

	return err
}
