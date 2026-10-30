// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package flight is golang.org/x/sync/singleflight with typed results, so
// that callers sharing a fetch do not assert its result back from any,
// and with a joined bit that says which caller did the work.
package flight

import (
	"sync/atomic"

	"golang.org/x/sync/singleflight"
)

// Group runs one call per key at a time, sharing its result with every
// concurrent caller for the key. The zero value is ready to use.
type Group[T any] struct {
	g singleflight.Group
}

// Do calls fn, or waits for the call already running for key, and returns
// its result. joined reports whether this caller waited for another's
// call instead of running fn itself. singleflight's own "shared" bit is
// not that: it is true for the caller that ran fn too, whenever anyone
// else waited for it.
func (g *Group[T]) Do(key string, fn func() (T, error)) (v T, err error, joined bool) {
	ran := false

	r, err, _ := g.g.Do(key, func() (any, error) {
		ran = true

		return fn()
	})
	v, _ = r.(T)

	return v, err, !ran
}

// Result is what DoChan delivers.
type Result[T any] struct {
	Val T
	Err error
	// Joined reports whether this caller waited for another's call
	// instead of starting its own; see Do.
	Joined bool
}

// DoChan is Do, delivering the result on the returned channel instead of
// waiting for it, so that the caller can stop waiting while the call
// carries on.
func (g *Group[T]) DoChan(key string, fn func() (T, error)) <-chan Result[T] {
	var ran atomic.Bool

	ch := g.g.DoChan(key, func() (any, error) {
		ran.Store(true)

		return fn()
	})
	out := make(chan Result[T], 1)

	go func() {
		r := <-ch
		v, _ := r.Val.(T)
		out <- Result[T]{Val: v, Err: r.Err, Joined: !ran.Load()}
	}()

	return out
}
