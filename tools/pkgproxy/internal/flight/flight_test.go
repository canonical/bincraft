// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package flight_test

import (
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"gitlab.com/zygoon/pkgproxy/internal/flight"
)

func TestDo(t *testing.T) {
	var g flight.Group[int]

	v, err, joined := g.Do("k", func() (int, error) { return 42, nil })
	if v != 42 || err != nil || joined {
		t.Errorf("Do = %d, %v, %v; want 42, nil, false", v, err, joined)
	}
}

func TestDoError(t *testing.T) {
	var g flight.Group[*int]

	boom := errors.New("boom")

	v, err, _ := g.Do("k", func() (*int, error) { return nil, boom })
	if v != nil || !errors.Is(err, boom) {
		t.Errorf("Do = %v, %v; want nil, boom", v, err)
	}
}

// TestDoChanShares: a Do for a key whose DoChan call is still running
// joins it, and both get its typed result. Only the Do joined: the DoChan
// caller ran the call, others waiting for it or not.
func TestDoChanShares(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var (
			g     flight.Group[string]
			calls atomic.Int32
		)

		release := make(chan struct{})

		ch := g.DoChan("k", func() (string, error) {
			calls.Add(1)
			<-release

			return "shared", nil
		})

		var (
			v      string
			err    error
			joined bool
		)

		done := make(chan struct{})

		go func() {
			defer close(done)

			v, err, joined = g.Do("k", func() (string, error) {
				calls.Add(1)
				return "own", nil
			})
		}()

		// Returns once Do is blocked waiting for the DoChan call.
		synctest.Wait()
		close(release)

		<-done

		res := <-ch

		if res.Val != "shared" || res.Err != nil || res.Joined {
			t.Errorf("DoChan result = %+v, want shared, nil, not joined", res)
		}

		if v != "shared" || err != nil || !joined {
			t.Errorf("Do = %q, %v, %v; want shared, nil, true", v, err, joined)
		}

		if n := calls.Load(); n != 1 {
			t.Errorf("calls = %d, want 1", n)
		}
	})
}

func TestDoChanError(t *testing.T) {
	var g flight.Group[*int]

	boom := errors.New("boom")

	res := <-g.DoChan("k", func() (*int, error) { return nil, boom })
	if res.Val != nil || !errors.Is(res.Err, boom) || res.Joined {
		t.Errorf("DoChan result = %+v, want nil, boom, false", res)
	}
}

// TestDoLeaderDidNotJoin: of two Do calls sharing one call, the one that
// ran it did not join, though singleflight calls its result shared.
func TestDoLeaderDidNotJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g flight.Group[int]

		release := make(chan struct{})
		leaderJoined := make(chan bool, 1)

		go func() {
			_, _, joined := g.Do("k", func() (int, error) {
				<-release
				return 1, nil
			})
			leaderJoined <- joined
		}()

		synctest.Wait()

		followerJoined := make(chan bool, 1)

		go func() {
			_, _, joined := g.Do("k", func() (int, error) { return 2, nil })
			followerJoined <- joined
		}()

		synctest.Wait()
		close(release)

		if <-leaderJoined {
			t.Error("the caller that ran the call reports it joined")
		}

		if !<-followerJoined {
			t.Error("the caller that waited reports it did not join")
		}
	})
}
