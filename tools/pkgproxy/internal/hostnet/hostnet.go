// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package hostnet follows whether the host pkgproxy runs on is offline, so
// that pkgproxy can go offline with it (-auto-offline,
// gitlab.com/zygoon/pkgproxy#55). A Watcher puts an offline.Switch in an
// automatic override while the host is offline, and ends it when the host
// is back.
//
// What "offline" means is a Trigger:
//
//   - TriggerNetwork: the host has no usable default route, IPv4 or IPv6.
//     That is what airplane mode does on any desktop (a blocked radio
//     takes its interface down, and the routes through it go), and also a
//     cable pulled out or a Wi-Fi network out of reach; and it is not
//     fooled by airplane mode with a wired network, or by Wi-Fi turned
//     back on in flight. Whether the radios are all blocked only chooses
//     the reason shown.
//   - TriggerAirplaneMode: GNOME's airplane mode, read from rfkill: at
//     least one radio, and none unblocked. Routes are ignored.
//
// On Linux the routes come from rtnetlink, which the snap's network plug
// allows, and rfkill from /sys/class/rfkill, which every snap may read.
// Nothing tells a strictly confined daemon when a radio is blocked (the
// uevent socket needs the network-observe plug), so rfkill is read again
// every RadioPollInterval, and at every link or route change, which is
// what a radio being blocked usually causes.
package hostnet

import (
	"context"
	"log/slog"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

// Trigger is what makes a Watcher take the host to be offline.
type Trigger int

const (
	// TriggerOff never does: there is no Watcher. The default.
	TriggerOff Trigger = iota
	// TriggerNetwork: the host has no usable default route.
	TriggerNetwork
	// TriggerAirplaneMode: there is a radio, and every radio is blocked.
	TriggerAirplaneMode
)

// Trigger names, as the -auto-offline flag spells them.
const (
	nameOff          = "off"
	nameNetwork      = "network"
	nameAirplaneMode = "airplane-mode"
)

func (t Trigger) String() string {
	switch t {
	case TriggerNetwork:
		return nameNetwork
	case TriggerAirplaneMode:
		return nameAirplaneMode
	default:
		return nameOff
	}
}

// ParseTrigger is the inverse of Trigger.String.
func ParseTrigger(s string) (Trigger, error) {
	switch s {
	case nameOff:
		return TriggerOff, nil
	case nameNetwork:
		return TriggerNetwork, nil
	case nameAirplaneMode:
		return TriggerAirplaneMode, nil
	default:
		return TriggerOff, l10n.D.Errorf("unknown automatic offline trigger %q (want %q, %q or %q)", s, nameOff, nameNetwork, nameAirplaneMode)
	}
}

// Source is where a Watcher learns the state of the host from. NewSource
// returns the host's own; tests use a fake.
type Source interface {
	// DefaultRoute reports whether the host has a usable default route.
	DefaultRoute() (bool, error)
	// AirplaneMode reports whether the host has at least one radio, and
	// all of them are blocked.
	AirplaneMode() (bool, error)
	// Subscribe returns a channel that receives a value, soon after, when
	// a link or a route changes; values are coalesced, and carry nothing
	// but the hint to look again. It is closed when watching fails, or
	// once ctx is done.
	Subscribe(ctx context.Context) (<-chan struct{}, error)
}

// Timing of a Watcher. A state must hold for SettleTime before it is
// acted on (radios and routes come and go for a moment on suspend and
// resume, DHCP renewals and roaming between access points, and when USB
// network adapters are plugged in or out). The state is read again every
// ResyncInterval in case a change was missed, every PollInterval when
// changes cannot be watched at all, and every RadioPollInterval for
// TriggerAirplaneMode, as nothing announces a radio being blocked: the
// rfkill files are a few bytes each, and with SettleTime a radio toggled
// without any link change is acted on within ten seconds.
const (
	SettleTime        = 5 * time.Second
	ResyncInterval    = 60 * time.Second
	PollInterval      = 30 * time.Second
	RadioPollInterval = 5 * time.Second
)

// Log keys of a Watcher's messages.
const (
	logKeyReason   = "reason"
	logKeyMode     = "mode"
	logKeyTrigger  = "trigger"
	logKeyInterval = "interval"
)

// Watcher follows the host's state and switches Switch accordingly.
type Watcher struct {
	Trigger Trigger
	Source  Source
	Switch  *offline.Switch
	// Logger receives the transitions and the trouble. Nil logs nothing.
	Logger *slog.Logger
}

// Run watches until ctx is done. A host offline when Run starts takes the
// switch offline at once; after that, a change is acted on once it has
// held for SettleTime. Only edges move the switch: the host going offline
// starts an override (offline.Switch.SetAutomatic), and coming back ends
// it, so an explicit switch made meanwhile (offline.Switch.SetMode, which
// ends the override) holds until the host next goes offline. If the host's
// state cannot be read at all when Run starts, it logs why and returns.
func (w *Watcher) Run(ctx context.Context) {
	if w.Trigger == TriggerOff {
		return
	}

	interval := ResyncInterval

	events, err := w.Source.Subscribe(ctx)
	if err != nil {
		events = nil
		interval = PollInterval

		if w.Trigger == TriggerNetwork {
			w.log(ctx, slog.LevelWarn, i18n.MarkForTranslation("cannot watch the network for changes; checking it periodically"), logKeyInterval, PollInterval, logkey.Error, err)
		}
	}

	if w.Trigger == TriggerAirplaneMode {
		interval = RadioPollInterval
	}

	applied, err := w.check()
	if err != nil {
		w.log(ctx, slog.LevelWarn, i18n.MarkForTranslation("cannot tell whether this machine is offline; not going offline automatically"), logKeyTrigger, w.Trigger.String(), logkey.Error, err)

		return
	}

	if applied != "" {
		w.apply(ctx, "", applied)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var (
		settle  <-chan time.Time
		timer   *time.Timer
		failing bool
	)

	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		settled := false

		select {
		case <-ctx.Done():
			return
		case _, ok := <-events:
			if !ok {
				events = nil

				if w.Trigger == TriggerNetwork {
					w.log(ctx, slog.LevelWarn, i18n.MarkForTranslation("stopped watching the network for changes; checking it periodically"), logKeyInterval, PollInterval)
					ticker.Reset(PollInterval)
				}
			}
		case <-ticker.C:
		case <-settle:
			settle, settled = nil, true
		}

		reason, err := w.check()
		if err != nil {
			if !failing {
				w.log(ctx, slog.LevelWarn, i18n.MarkForTranslation("cannot tell whether this machine is offline"), logKeyTrigger, w.Trigger.String(), logkey.Error, err)
			}

			failing = true

			continue
		}

		failing = false

		switch {
		case reason == applied:
			if timer != nil {
				timer.Stop()
			}

			settle = nil
		case settled:
			w.apply(ctx, applied, reason)
			applied = reason
		case settle == nil:
			timer = time.NewTimer(SettleTime)
			settle = timer.C
		}
	}
}

// check returns why the host is offline (offline.AutomaticNoNetwork or
// offline.AutomaticAirplaneMode), or "" if it is not.
func (w *Watcher) check() (string, error) {
	if w.Trigger == TriggerAirplaneMode {
		airplane, err := w.Source.AirplaneMode()
		if err != nil || !airplane {
			return "", err
		}

		return offline.AutomaticAirplaneMode, nil
	}

	route, err := w.Source.DefaultRoute()
	if err != nil || route {
		return "", err
	}

	// The radios only choose the reason; one that cannot be read leaves
	// the plainer one.
	if airplane, err := w.Source.AirplaneMode(); err == nil && airplane {
		return offline.AutomaticAirplaneMode, nil
	}

	return offline.AutomaticNoNetwork, nil
}

// apply moves the switch from the state it was put in, from, to to.
func (w *Watcher) apply(ctx context.Context, from, to string) {
	switch {
	case from == "":
		w.Switch.SetAutomatic(to)
		w.log(ctx, slog.LevelWarn, i18n.MarkForTranslation("this machine is offline: going offline automatically"), logKeyReason, to)
	case to == "":
		w.Switch.SetAutomatic("")
		w.log(ctx, slog.LevelInfo, i18n.MarkForTranslation("this machine is online again: leaving the automatic offline mode"), logKeyMode, w.Switch.Mode().String())
	default:
		w.Switch.UpdateAutomatic(to)
	}
}

func (w *Watcher) log(ctx context.Context, level slog.Level, msg string, args ...any) {
	if w.Logger != nil {
		w.Logger.Log(ctx, level, msg, args...)
	}
}
