// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package revalidate bounds what revalidating a cached entry may cost a
// request that could be answered from the stale entry instead.
//
// Every side that caches mutable metadata (apt's dists/**, the Go module
// proxy's list/@latest/.info, LXD's simplestreams indexes) revalidates it
// once its TTL has passed, and serves the stale entry if the upstream fails
// (gitlab.com/zygoon/pkgproxy#33, #37). Waiting for that failure is the
// problem: an upstream that stopped answering costs every request its own
// dial or idle timeout, one file after another. So a revalidation runs
// detached from the request and shared by every request for the key, the
// request waits for it only Policy.Wait, and a host that failed is not
// asked again for Policy.RetryInterval, or until the offline mode
// changes: requests for entries it serves get the stale entry at once.
package revalidate

import (
	"context"
	"sync"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/flight"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// DefaultWait is how long a request waits for a revalidation by default;
// see Policy.Wait.
const DefaultWait = 10 * time.Second

// DefaultRetryInterval is how long a failed host is left alone by default;
// see Policy.RetryInterval.
const DefaultRetryInterval = time.Minute

// ErrSlow is returned by Do when the revalidation is still running after
// Policy.Wait. It carries on in the background.
var ErrSlow = l10n.D.Errorf("cannot check for updates: the upstream is too slow")

// ErrFailing is returned by Do, without revalidating, when the host failed
// within Policy.RetryInterval.
var ErrFailing = l10n.D.Errorf("cannot check for updates: the upstream failed recently")

// Policy configures one side's revalidations.
type Policy struct {
	// Wait is how long a request waits for a revalidation before it is
	// answered from the stale entry. Zero means DefaultWait.
	Wait time.Duration
	// RetryInterval is how long a host that failed — was unreachable,
	// stalled, answered 5xx, or ran past Wait — is not asked to
	// revalidate. Zero means DefaultRetryInterval.
	RetryInterval time.Duration
	// Now returns the current time. Nil means time.Now.
	Now func() time.Time
	// Epoch returns the epoch of the side's offline switch
	// (offline.Switch.Epoch). A failure recorded in another epoch is
	// forgotten: changing the offline mode asks the upstreams again. Nil
	// means one epoch for ever.
	Epoch func() uint64
}

func (p Policy) wait() time.Duration {
	if p.Wait > 0 {
		return p.Wait
	}

	return DefaultWait
}

func (p Policy) retryInterval() time.Duration {
	if p.RetryInterval > 0 {
		return p.RetryInterval
	}

	return DefaultRetryInterval
}

func (p Policy) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}

	return time.Now()
}

func (p Policy) epoch() uint64 {
	if p.Epoch != nil {
		return p.Epoch()
	}

	return 0
}

// Group runs one side's revalidations, whose results are T, and remembers
// which of its upstream hosts failed. The zero value is ready to use.
type Group[T any] struct {
	group flight.Group[T]

	mu      sync.Mutex
	failing map[string]failure
}

// failure is when a host failed, and in which epoch.
type failure struct {
	at    time.Time
	epoch uint64
}

// Do revalidates the entry at key, served by host, with fetch, for a
// request that has the stale entry to fall back on. fetch runs detached
// from ctx and is shared by concurrent calls for key; it reports the
// host's health with Failed or Answered, since only it knows what an
// answer means.
//
// Do returns ErrFailing without calling fetch if host failed recently, and
// ErrSlow, marking host as failed, if fetch is still running after
// p.Wait; the caller then serves the stale entry. If ctx is done first it
// returns ctx's error. Otherwise it returns fetch's result, and joined
// says whether another request started it.
func (g *Group[T]) Do(ctx context.Context, p Policy, host, key string, fetch func(context.Context) (T, error)) (v T, joined bool, err error) {
	if g.failingRecently(p, host) {
		return v, false, ErrFailing
	}

	ch := g.group.DoChan(key, func() (T, error) {
		return fetch(context.WithoutCancel(ctx))
	})

	t := time.NewTimer(p.wait())
	defer t.Stop()

	select {
	case res := <-ch:
		return res.Val, res.Joined, res.Err
	case <-t.C:
		g.Failed(p, host)

		return v, false, ErrSlow
	case <-ctx.Done():
		return v, false, ctx.Err()
	}
}

// Failed records that host could not be relied on: it was unreachable,
// stalled or answered 5xx.
func (g *Group[T]) Failed(p Policy, host string) {
	if host == "" {
		return
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if g.failing == nil {
		g.failing = map[string]failure{}
	}

	g.failing[host] = failure{at: p.now(), epoch: p.epoch()}
}

// Answered records that host answered.
func (g *Group[T]) Answered(host string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	delete(g.failing, host)
}

// Note records the outcome of a request to host: a transport error or a
// 5xx is a failure, any other answer is not.
func (g *Group[T]) Note(p Policy, host string, status int, err error) {
	if err != nil || status >= 500 {
		g.Failed(p, host)
	} else {
		g.Answered(host)
	}
}

func (g *Group[T]) failingRecently(p Policy, host string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	f, ok := g.failing[host]
	if !ok {
		return false
	}

	if f.epoch != p.epoch() || p.now().Sub(f.at) >= p.retryInterval() {
		delete(g.failing, host)
		return false
	}

	return true
}
