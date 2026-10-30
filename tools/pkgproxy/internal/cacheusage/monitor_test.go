// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package cacheusage

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// fakeScan is a scan that blocks until released, counting its runs.
type fakeScan struct {
	runs    atomic.Int32
	release chan struct{}
	err     error
}

func (f *fakeScan) scan(ctx context.Context) (*Report, error) {
	n := f.runs.Add(1)

	select {
	case <-f.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	if f.err != nil {
		return nil, f.err
	}

	return &Report{Total: int64(n)}, nil
}

func TestMonitorWaitsBriefly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeScan{release: make(chan struct{})}
		m := NewMonitor(t.Context(), f.scan)

		start := time.Now()
		st := m.Status(t.Context())

		if waited := time.Since(start); waited != DefaultWait {
			t.Errorf("waited %v, want %v", waited, DefaultWait)
		}

		if st.Report != nil || !st.Measuring || st.Err != nil {
			t.Errorf("Status while measuring = %+v", st)
		}

		// A second view joins the running scan.
		go m.Status(t.Context())
		synctest.Wait()

		close(f.release)
		synctest.Wait()

		st = m.Status(t.Context())
		if st.Report == nil || st.Report.Total != 1 || st.Measuring || st.Age != 0 {
			t.Errorf("Status after the scan = %+v", st)
		}

		if n := f.runs.Load(); n != 1 {
			t.Errorf("scanned %d times, want 1", n)
		}
	})
}

func TestMonitorFastScanIsAwaited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeScan{release: make(chan struct{})}
		close(f.release)

		m := NewMonitor(t.Context(), f.scan)

		start := time.Now()
		st := m.Status(t.Context())

		if time.Since(start) != 0 || st.Report == nil || st.Measuring {
			t.Errorf("Status = %+v after %v", st, time.Since(start))
		}
	})
}

func TestMonitorRefreshesStaleReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeScan{release: make(chan struct{}, 2)}
		f.release <- struct{}{}

		m := NewMonitor(t.Context(), f.scan)
		m.Status(t.Context())

		time.Sleep(DefaultMaxAge - time.Second)

		if st := m.Status(t.Context()); st.Report.Total != 1 || st.Age != DefaultMaxAge-time.Second || st.Measuring {
			t.Errorf("Status of a fresh report = %+v", st)
		}

		time.Sleep(time.Second)

		// Stale: a new scan starts, and the old report is served while
		// it runs.
		st := m.Status(t.Context())
		if st.Report.Total != 1 || !st.Measuring || st.Age != DefaultMaxAge+DefaultWait {
			t.Errorf("Status of a stale report = %+v", st)
		}

		f.release <- struct{}{}

		synctest.Wait()

		if st := m.Status(t.Context()); st.Report.Total != 2 || st.Measuring {
			t.Errorf("Status after the refresh = %+v", st)
		}
	})
}

func TestMonitorKeepsReportOnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeScan{release: make(chan struct{}, 2)}
		f.release <- struct{}{}

		m := NewMonitor(t.Context(), f.scan)
		m.Status(t.Context())

		time.Sleep(DefaultMaxAge)

		boom := errors.New("boom")
		f.err = boom
		f.release <- struct{}{}

		st := m.Status(t.Context())
		if !errors.Is(st.Err, boom) || st.Report == nil || st.Report.Total != 1 {
			t.Errorf("Status after a failed scan = %+v", st)
		}
	})
}

func TestMonitorShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		f := &fakeScan{release: make(chan struct{})}
		m := NewMonitor(ctx, f.scan)

		m.Status(t.Context())
		cancel()
		synctest.Wait()

		if st := m.Status(t.Context()); st.Err != nil || st.Report != nil {
			t.Errorf("Status after shutdown = %+v", st)
		}
	})
}
