// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"net/http"
	"testing"

	"gitlab.com/zygoon/go-cmdr/cmdtest"

	"gitlab.com/zygoon/pkgproxy/internal/adminapi"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

func TestCtlOffline_Help(t *testing.T) {
	inv := invoke(t, ctlName, offlineSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl offline [COMMAND] [...]

Available commands:
  status  show the offline mode and the upstreams left alone for now
  on      serve only from the cache, the mode "offline"
  off     go back to the mode "never": contact upstreams as needed
  mode    set the offline mode: "never", "store-overloaded" or "offline"
`))
}

func TestCtlOffline_Switch(t *testing.T) {
	var sw offline.Switch

	sockPath := unixServer(t, &adminapi.Handler{Offline: &sw})

	for _, tc := range []struct {
		args   []string
		want   string
		wantOn bool
	}{
		{[]string{offlineStatusSubcommandName}, "offline mode: \"never\"\n", false},
		{[]string{offlineOnSubcommandName}, "offline mode: \"offline\"\nthis lasts until pkgproxy restarts, which goes back to the mode \"never\"; start pkgproxy with \"-offline-mode offline\" to keep it\n", true},
		{[]string{offlineStatusSubcommandName}, "offline mode: \"offline\"\nthis lasts until pkgproxy restarts, which goes back to the mode \"never\"; start pkgproxy with \"-offline-mode offline\" to keep it\n", true},
		{[]string{offlineOffSubcommandName}, "offline mode: \"never\"\n", false},
		{[]string{offlineModeSubcommandName, "offline"}, "offline mode: \"offline\"\nthis lasts until pkgproxy restarts, which goes back to the mode \"never\"; start pkgproxy with \"-offline-mode offline\" to keep it\n", true},
		{[]string{offlineModeSubcommandName, "store-overloaded"}, "offline mode: \"store-overloaded\"\nthis lasts until pkgproxy restarts, which goes back to the mode \"never\"; start pkgproxy with \"-offline-mode store-overloaded\" to keep it\n", false},
		{[]string{offlineModeSubcommandName, "never"}, "offline mode: \"never\"\n", false},
	} {
		argv := []string{ctlName, offlineSubcommandName, tc.args[0], "-socket-path", sockPath}
		argv = append(argv, tc.args[1:]...)

		inv := invoke(t, argv...)
		check(t,
			inv.ExpectExitCode(0),
			inv.ExpectStdout(cmdtest.CannedOutput(tc.want)),
			inv.ExpectStderr(""))

		if sw.On() != tc.wantOn {
			t.Errorf("%v: Switch.On() = %v, want %v", tc.args, sw.On(), tc.wantOn)
		}
	}
}

func TestCtlOffline_NotConfigured(t *testing.T) {
	sockPath := unixServer(t, &adminapi.Handler{})

	inv := invoke(t, ctlName, offlineSubcommandName, offlineOnSubcommandName, "-socket-path", sockPath)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStderrFragment("offline switch not configured"))
}

func TestCtlOffline_NoDaemon(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, offlineSubcommandName, offlineStatusSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStderrFragment("cannot reach pkgproxy's admin socket"))
}

func TestCtlOffline_RejectsArguments(t *testing.T) {
	inv := invoke(t, ctlName, offlineSubcommandName, offlineOnSubcommandName, "extra")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("Usage: pkgproxyctl offline on [OPTIONS]\n"),
		inv.ExpectStderrFragment("\npkgproxyctl error: cannot run pkgproxyctl offline on: unexpected arguments: \"extra\"\n"))
}

func TestCtlOffline_ModeWrongArgCount(t *testing.T) {
	inv := invoke(t, ctlName, offlineSubcommandName, offlineModeSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("Usage: pkgproxyctl offline mode [OPTIONS] MODE\n"),
		inv.ExpectStderrFragment("\npkgproxyctl error: cannot set the offline mode: expected one MODE argument, got 0\n"))
}

func TestCtlOfflineMode_Help(t *testing.T) {
	inv := invoke(t, ctlName, offlineSubcommandName, offlineModeSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl offline mode [OPTIONS] MODE

Set how pkgproxy uses its upstreams. MODE is one of:

    never             contact upstreams as needed
    store-overloaded  serve from the cache while an upstream is in trouble
    offline           serve only from the cache and contact no upstream

Available options:
  -keep-automatic
    <TAB>set the mode that applies once this machine is online again, and stay offline while it is not (-auto-offline); the snap's configure hook uses it
  -socket-path string
    <TAB>pkgproxy's admin socket (default: $SNAP_COMMON/admin.sock in the snap, otherwise /run/pkgproxy/admin.sock)
`))
}

func TestCtlOfflineOn_Help(t *testing.T) {
	inv := invoke(t, ctlName, offlineSubcommandName, offlineOnSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl offline on [OPTIONS]

Make pkgproxy serve only from its cache and contact no upstream, the same
as the mode "offline".

Available options:
  -socket-path string
    <TAB>pkgproxy's admin socket (default: $SNAP_COMMON/admin.sock in the snap, otherwise /run/pkgproxy/admin.sock)
`))
}

// TestCtlOffline_ImplicitStatus checks that "pkgproxyctl offline" without
// a command runs status, the router's Implicit command: it asks the
// daemon, rather than printing the usage.
func TestCtlOffline_ImplicitStatus(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, offlineSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("cannot reach pkgproxy's admin socket"))
}

func TestCtlOffline_ModeRejectsUnknown(t *testing.T) {
	inv := invoke(t, ctlName, offlineSubcommandName, offlineModeSubcommandName, "sometimes")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStderrFragment(`unknown offline mode "sometimes"`))
}

func TestCtlOffline_StatusListsUpstreams(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pkgproxy/v1/offline", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"mode":"store-overloaded","upstreams":[{"host":"api.snapcraft.io","state":"open","retry_in_seconds":30},{"host":"deb.debian.org","state":"half-open"}]}`))
	})

	sockPath := unixServer(t, mux)

	inv := invoke(t, ctlName, offlineSubcommandName, offlineStatusSubcommandName, "-socket-path", sockPath)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`offline mode: "store-overloaded"
upstream api.snapcraft.io: open, next probe in 30 s
upstream deb.debian.org: half-open
`),
		inv.ExpectStderr(""))
}

// TestCtlOffline_StatusDecodesTheAdminAPI runs the command against the
// real admin API, not a canned answer, so the two cannot drift apart in
// what they call the time left.
func TestCtlOffline_StatusDecodesTheAdminAPI(t *testing.T) {
	sw := new(offline.Switch)
	sw.SetMode(offline.ModeStoreOverloaded)

	rt := sw.Transport(failingRoundTripper{})

	for range offline.DefaultOpenAfterCount {
		req, err := http.NewRequest(http.MethodGet, "http://store.example/", nil)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := rt.RoundTrip(req); err == nil { //nolint:bodyclose // always fails
			t.Fatal("round trip did not fail")
		}
	}

	sockPath := unixServer(t, &adminapi.Handler{Offline: sw})

	inv := invoke(t, ctlName, offlineSubcommandName, offlineStatusSubcommandName, "-socket-path", sockPath)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`offline mode: "store-overloaded"
upstream store.example: open, next probe in 30 s
this lasts until pkgproxy restarts, which goes back to the mode "never"; start pkgproxy with "-offline-mode store-overloaded" to keep it
`),
		inv.ExpectStderr(""))
}

// TestCtlOffline_StatusAutomatic pins what status says while the daemon
// is offline because the machine is (-auto-offline), against the real
// admin API: why, and which mode applies again, and no "this lasts until
// pkgproxy restarts" for the override, which a restart does not keep.
func TestCtlOffline_StatusAutomatic(t *testing.T) {
	for _, tc := range []struct {
		reason, want string
	}{
		{offline.AutomaticNoNetwork, `offline mode: "offline"
offline automatically, because this machine has no network; the mode "store-overloaded" applies again when it is back
`},
		{offline.AutomaticAirplaneMode, `offline mode: "offline"
offline automatically, because of airplane mode; the mode "store-overloaded" applies again when it ends
`},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			sw := new(offline.Switch)
			sw.SetMode(offline.ModeStoreOverloaded)
			sw.SetAutomatic(tc.reason)

			sockPath := unixServer(t, &adminapi.Handler{Offline: sw, OfflineStartMode: offline.ModeStoreOverloaded, AutoOffline: "network"})

			inv := invoke(t, ctlName, offlineSubcommandName, offlineStatusSubcommandName, "-socket-path", sockPath)
			check(t,
				inv.ExpectExitCode(0),
				inv.ExpectStdout(cmdtest.CannedOutput(tc.want)),
				inv.ExpectStderr(""))
		})
	}
}

// TestCtlOffline_KeepAutomatic pins that "offline mode -keep-automatic",
// which the snap's configure hook runs, sets the mode to come back to and
// leaves the daemon offline, while a plain "offline off" goes online.
func TestCtlOffline_KeepAutomatic(t *testing.T) {
	sw := new(offline.Switch)
	sw.SetAutomatic(offline.AutomaticNoNetwork)

	sockPath := unixServer(t, &adminapi.Handler{Offline: sw, AutoOffline: "network"})

	inv := invoke(t, ctlName, offlineSubcommandName, offlineModeSubcommandName, "-socket-path", sockPath, "-keep-automatic", "store-overloaded")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`offline mode: "offline"
offline automatically, because this machine has no network; the mode "store-overloaded" applies again when it is back
this lasts until pkgproxy restarts, which goes back to the mode "never"; start pkgproxy with "-offline-mode store-overloaded" to keep it
`),
		inv.ExpectStderr(""))

	inv = invoke(t, ctlName, offlineSubcommandName, offlineOffSubcommandName, "-socket-path", sockPath)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("offline mode: \"never\"\n"),
		inv.ExpectStderrFragment(""))

	if sw.Automatic() != "" || sw.On() {
		t.Error("offline off did not end the automatic override")
	}
}

type failingRoundTripper struct{}

func (failingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("connection refused")
}
