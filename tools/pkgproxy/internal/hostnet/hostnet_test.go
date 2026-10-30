// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package hostnet

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

func TestParseTrigger(t *testing.T) {
	for _, tr := range []Trigger{TriggerOff, TriggerNetwork, TriggerAirplaneMode} {
		got, err := ParseTrigger(tr.String())
		if err != nil || got != tr {
			t.Errorf("ParseTrigger(%q) = %v, %v; want %v", tr.String(), got, err, tr)
		}
	}

	for _, s := range []string{"", "true", "on", "Network"} {
		if _, err := ParseTrigger(s); err == nil {
			t.Errorf("ParseTrigger(%q) succeeded", s)
		}
	}
}

// fakeSource is a host whose state the test sets.
type fakeSource struct {
	mu       sync.Mutex
	route    bool
	airplane bool
	err      error

	subErr error
	events chan struct{}
}

func newFakeSource() *fakeSource {
	return &fakeSource{route: true, events: make(chan struct{}, 1)}
}

func (f *fakeSource) DefaultRoute() (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.route, f.err
}

func (f *fakeSource) AirplaneMode() (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.airplane, f.err
}

func (f *fakeSource) Subscribe(context.Context) (<-chan struct{}, error) {
	if f.subErr != nil {
		return nil, f.subErr
	}

	return f.events, nil
}

// set changes the host's state and, with notify, announces it as a link
// change would.
func (f *fakeSource) set(route, airplane, notify bool) {
	f.mu.Lock()
	f.route, f.airplane = route, airplane
	f.mu.Unlock()

	if notify {
		select {
		case f.events <- struct{}{}:
		default:
		}
	}
}

// run starts a Watcher in the bubble, and returns a function that stops it
// and waits for it to return.
func run(t *testing.T, trigger Trigger, src Source, sw *offline.Switch) (stop func()) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		(&Watcher{Trigger: trigger, Source: src, Switch: sw}).Run(ctx)
	}()

	synctest.Wait()

	return func() {
		cancel()
		<-done
	}
}

func assertSwitch(t *testing.T, sw *offline.Switch, mode offline.Mode, automatic string) {
	t.Helper()

	if got := sw.Mode(); got != mode {
		t.Errorf("mode = %q, want %q", got, mode)
	}

	if got := sw.Automatic(); got != automatic {
		t.Errorf("automatic = %q, want %q", got, automatic)
	}
}

func TestWatcher_NetworkGoesAndComesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()

		var sw offline.Switch

		sw.SetMode(offline.ModeStoreOverloaded)

		defer run(t, TriggerNetwork, src, &sw)()

		assertSwitch(t, &sw, offline.ModeStoreOverloaded, "")

		src.set(false, false, true)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeStoreOverloaded, "") // not settled yet

		time.Sleep(SettleTime)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticNoNetwork)

		if got := sw.ConfiguredMode(); got != offline.ModeStoreOverloaded {
			t.Errorf("configured mode = %q, want %q", got, offline.ModeStoreOverloaded)
		}

		src.set(true, false, true)
		time.Sleep(SettleTime)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeStoreOverloaded, "")
	})
}

func TestWatcher_OfflineAtStartIsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()
		src.set(false, true, false)

		var sw offline.Switch

		defer run(t, TriggerNetwork, src, &sw)()

		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticAirplaneMode)
	})
}

func TestWatcher_FlapIsIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()

		var sw offline.Switch

		defer run(t, TriggerNetwork, src, &sw)()

		src.set(false, false, true)
		time.Sleep(SettleTime - time.Second)
		src.set(true, false, true)
		synctest.Wait()

		// Gone again, but only for less than SettleTime since.
		time.Sleep(2 * time.Second)
		src.set(false, false, true)
		time.Sleep(SettleTime - time.Second)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeNever, "")

		time.Sleep(time.Second)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticNoNetwork)
	})
}

func TestWatcher_ExplicitModeHoldsUntilTheNextEdge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()
		src.set(false, false, false)

		var sw offline.Switch

		defer run(t, TriggerNetwork, src, &sw)()

		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticNoNetwork)

		// pkgproxyctl offline off.
		sw.SetMode(offline.ModeNever)
		assertSwitch(t, &sw, offline.ModeNever, "")

		// Still offline, now in airplane mode: a new reason is not an edge.
		src.set(false, true, true)
		time.Sleep(SettleTime + ResyncInterval)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeNever, "")

		// Back, then gone again: that is an edge.
		src.set(true, false, true)
		time.Sleep(SettleTime)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeNever, "")

		src.set(false, false, true)
		time.Sleep(SettleTime)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticNoNetwork)
	})
}

func TestWatcher_ReasonChangesInPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()
		src.set(false, false, false)

		var sw offline.Switch

		defer run(t, TriggerNetwork, src, &sw)()

		src.set(false, true, true)
		time.Sleep(SettleTime)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticAirplaneMode)
	})
}

func TestWatcher_ResyncCatchesAMissedChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()

		var sw offline.Switch

		defer run(t, TriggerNetwork, src, &sw)()

		src.set(false, false, false) // no event
		time.Sleep(ResyncInterval - time.Second)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeNever, "")

		time.Sleep(time.Second + SettleTime)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticNoNetwork)
	})
}

func TestWatcher_PollsWhenChangesCannotBeWatched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()
		src.subErr = errors.New("permission denied")

		var sw offline.Switch

		defer run(t, TriggerNetwork, src, &sw)()

		src.set(false, false, false)
		time.Sleep(PollInterval + SettleTime)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticNoNetwork)
	})
}

func TestWatcher_PollsWhenWatchingStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()

		var sw offline.Switch

		defer run(t, TriggerNetwork, src, &sw)()

		close(src.events)
		synctest.Wait()

		src.set(false, false, false)
		time.Sleep(PollInterval + SettleTime)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticNoNetwork)
	})
}

func TestWatcher_AirplaneModeIgnoresRoutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()

		var sw offline.Switch

		defer run(t, TriggerAirplaneMode, src, &sw)()

		src.set(false, false, true)
		time.Sleep(SettleTime + RadioPollInterval)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeNever, "")

		// A radio blocked with no link change is seen by the next poll.
		src.set(true, true, false)
		time.Sleep(RadioPollInterval + SettleTime)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticAirplaneMode)

		// A link change is a hint to look at once.
		src.set(true, false, true)
		time.Sleep(SettleTime)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeNever, "")
	})
}

func TestWatcher_UnreadableAtStartGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()
		src.err = errors.New("permission denied")

		var sw offline.Switch

		ctx := t.Context()
		(&Watcher{Trigger: TriggerNetwork, Source: src, Switch: &sw}).Run(ctx) // returns
		assertSwitch(t, &sw, offline.ModeNever, "")
	})
}

func TestWatcher_ErrorsKeepTheState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFakeSource()
		src.set(false, false, false)

		var sw offline.Switch

		defer run(t, TriggerNetwork, src, &sw)()

		src.mu.Lock()
		src.err = errors.New("transient")
		src.mu.Unlock()

		time.Sleep(2 * ResyncInterval)
		synctest.Wait()
		assertSwitch(t, &sw, offline.ModeOffline, offline.AutomaticNoNetwork)
	})
}
