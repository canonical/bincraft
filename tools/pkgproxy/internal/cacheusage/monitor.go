// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package cacheusage

import (
	"context"
	"sync"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// Space is the free and the total space of a file system, in bytes.
type Space struct {
	Free  int64
	Total int64
}

// DiskSpace returns the space left for unprivileged users, and the size,
// of the file system dir is on.
func DiskSpace(dir string) (Space, error) {
	sp, supported, err := statfs(dir)
	if !supported {
		return Space{}, l10n.D.Errorf("cannot measure free disk space on this system")
	}

	return sp, err
}

// Default freshness of a Monitor: a report older than DefaultMaxAge is
// measured again when asked for, and Status waits up to DefaultWait for a
// measurement in progress before answering without it.
const (
	DefaultMaxAge = time.Minute
	DefaultWait   = time.Second
)

// Monitor keeps the last Report of a scan, measuring again in the
// background, when asked for one, once it is older than MaxAge: walking a
// large cache takes far too long for a page view, and nothing is walked
// while nobody looks.
type Monitor struct {
	// MaxAge and Wait default to DefaultMaxAge and DefaultWait.
	MaxAge time.Duration
	Wait   time.Duration

	ctx  context.Context
	scan func(context.Context) (*Report, error)

	mu      sync.Mutex
	report  *Report
	err     error
	at      time.Time
	running chan struct{}
}

// NewMonitor returns a Monitor measuring with scan. Scans run under ctx,
// the daemon's lifetime, not under the request that asked for one.
func NewMonitor(ctx context.Context, scan func(context.Context) (*Report, error)) *Monitor {
	return &Monitor{ctx: ctx, scan: scan}
}

// Status is what a Monitor knows when asked.
type Status struct {
	// Report is the last measurement, nil before the first one ends.
	Report *Report
	// Err is why the last measurement failed, if it did; Report is then
	// the last one that did not.
	Err error
	// Age is how long ago Report, or Err, was measured.
	Age time.Duration
	// Measuring is true while a measurement runs.
	Measuring bool
}

// Status returns what m knows, after starting a measurement if the last
// one is older than MaxAge, and waiting up to Wait for one in progress (or
// until ctx is done).
func (m *Monitor) Status(ctx context.Context) Status {
	m.mu.Lock()

	if m.running == nil && (m.at.IsZero() || time.Since(m.at) >= m.maxAge()) {
		m.start()
	}

	running := m.running

	m.mu.Unlock()

	if running != nil {
		timer := time.NewTimer(m.wait())

		select {
		case <-running:
		case <-timer.C:
		case <-ctx.Done():
		}

		timer.Stop()
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st := Status{Report: m.report, Err: m.err, Measuring: m.running != nil}
	if !m.at.IsZero() {
		st.Age = time.Since(m.at)
	}

	return st
}

// start runs a scan in the background. m.mu is held.
func (m *Monitor) start() {
	done := make(chan struct{})
	m.running = done

	go func() {
		defer close(done)

		rep, err := m.scan(m.ctx)

		m.mu.Lock()
		defer m.mu.Unlock()

		m.running = nil

		if m.ctx.Err() != nil {
			return // shutting down: nothing was measured
		}

		m.at, m.err = time.Now(), err
		if err == nil {
			m.report = rep
		}
	}()
}

func (m *Monitor) maxAge() time.Duration {
	if m.MaxAge > 0 {
		return m.MaxAge
	}

	return DefaultMaxAge
}

func (m *Monitor) wait() time.Duration {
	if m.Wait > 0 {
		return m.Wait
	}

	return DefaultWait
}
