// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package revalidate_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/revalidate"
)

// clock is a Policy.Now that tests move by hand.
type clock struct{ ns atomic.Int64 }

func (c *clock) now() time.Time          { return time.Unix(0, c.ns.Load()) }
func (c *clock) advance(d time.Duration) { c.ns.Add(int64(d)) }

func TestDoReturnsTheResult(t *testing.T) {
	var g revalidate.Group[any]

	v, _, err := g.Do(t.Context(), revalidate.Policy{}, "host", "key", func(context.Context) (any, error) {
		return "fresh", nil
	})
	if err != nil || v != "fresh" {
		t.Fatalf("Do = %v, %v; want fresh, nil", v, err)
	}
}

// TestDoGivesUpOnASlowHost: a revalidation still running after Wait is left
// to finish in the background, and its host is not asked again until
// RetryInterval has passed.
func TestDoGivesUpOnASlowHost(t *testing.T) {
	var (
		g     revalidate.Group[any]
		c     clock
		calls atomic.Int32
	)

	p := revalidate.Policy{Wait: 20 * time.Millisecond, RetryInterval: time.Minute, Now: c.now}
	release := make(chan struct{})
	finished := make(chan struct{})

	_, _, err := g.Do(t.Context(), p, "host", "a", func(ctx context.Context) (any, error) {
		defer close(finished)

		calls.Add(1)
		<-release

		return nil, ctx.Err() // detached: never cancelled
	})
	if !errors.Is(err, revalidate.ErrSlow) {
		t.Fatalf("slow revalidation: err = %v, want ErrSlow", err)
	}

	fetch := func(context.Context) (any, error) {
		calls.Add(1)
		return nil, nil
	}

	if _, _, err := g.Do(t.Context(), p, "host", "b", fetch); !errors.Is(err, revalidate.ErrFailing) {
		t.Errorf("same host: err = %v, want ErrFailing", err)
	}

	if _, _, err := g.Do(t.Context(), p, "other", "c", fetch); err != nil {
		t.Errorf("other host: err = %v, want nil", err)
	}

	close(release)
	<-finished

	if n := calls.Load(); n != 2 {
		t.Errorf("fetch calls = %d, want 2 (the failing host is not asked)", n)
	}

	c.advance(time.Minute)

	if _, _, err := g.Do(t.Context(), p, "host", "b", fetch); err != nil {
		t.Errorf("after RetryInterval: err = %v, want nil", err)
	}
}

// TestNote: a transport error or 5xx marks the host as failing, any other
// answer clears it.
func TestNote(t *testing.T) {
	var g revalidate.Group[any]

	p := revalidate.Policy{}
	fetch := func(context.Context) (any, error) { return nil, nil }

	for _, tc := range []struct {
		name    string
		status  int
		err     error
		failing bool
	}{
		{"transport error", 0, errors.New("refused"), true},
		{"answered", http.StatusNotFound, nil, false},
		{"server error", http.StatusBadGateway, nil, true},
		{"ok", http.StatusOK, nil, false},
	} {
		g.Note(p, "host", tc.status, tc.err)

		_, _, err := g.Do(t.Context(), p, "host", "key", fetch)
		if got := errors.Is(err, revalidate.ErrFailing); got != tc.failing {
			t.Errorf("%s: failing = %v, want %v", tc.name, got, tc.failing)
		}
	}
}

// TestFailedIsForgottenWithTheOfflineMode: a host that failed is asked
// again once the offline mode changes, before RetryInterval has passed.
func TestFailedIsForgottenWithTheOfflineMode(t *testing.T) {
	var (
		g  revalidate.Group[any]
		sw offline.Switch
	)

	p := revalidate.Policy{Epoch: sw.Epoch}
	fetch := func(context.Context) (any, error) { return nil, nil }

	sw.SetMode(offline.ModeStoreOverloaded)
	g.Failed(p, "host")

	if _, _, err := g.Do(t.Context(), p, "host", "key", fetch); !errors.Is(err, revalidate.ErrFailing) {
		t.Fatalf("same mode: err = %v, want ErrFailing", err)
	}

	sw.SetMode(offline.ModeNever)

	if _, _, err := g.Do(t.Context(), p, "host", "key", fetch); err != nil {
		t.Errorf("after a mode change: err = %v, want nil", err)
	}
}
