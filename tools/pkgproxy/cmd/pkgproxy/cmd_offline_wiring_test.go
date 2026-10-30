// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/text/language"

	"gitlab.com/zygoon/pkgproxy/internal/hostnet"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

// offlineWiringCmd is the daemon command after a real -check-config run
// of the command tree with the given arguments, so its flags (and the
// environment) were applied the way a user's are.
func offlineWiringCmd(t *testing.T, args ...string) *pkgproxyCmd {
	t.Helper()

	cmd := &pkgproxyCmd{}

	argv := []string{appName, "-check-config", "-cache-dir", t.TempDir()}
	argv = append(argv, args...)

	inv := invokeWith(t, newMainCmdFor(cmd), language.English, argv...)
	check(t, inv.ExpectExitCode(0), inv.ExpectStderr(""))

	return cmd
}

func TestOfflineFlag(t *testing.T) {
	if cmd := offlineWiringCmd(t); cmd.offlineMode != offline.ModeNever {
		t.Error("offline is on by default")
	}

	if cmd := offlineWiringCmd(t, "-offline"); cmd.offlineMode != offline.ModeOffline {
		t.Error("-offline did not turn offline on")
	}
}

func TestOfflineEnvironment(t *testing.T) {
	t.Setenv("PKGPROXY_OFFLINE", "true")

	if cmd := offlineWiringCmd(t); cmd.offlineMode != offline.ModeOffline {
		t.Error("PKGPROXY_OFFLINE=true did not turn offline on")
	}
}

// TestAutoOfflineDefault pins -auto-offline's default, which follows the
// network on Linux only (elsewhere every other trigger refuses to start),
// and that the flag and the environment (as `snap set pkgproxy
// auto-offline=off` sets it) still turn it off.
func TestAutoOfflineDefault(t *testing.T) {
	t.Setenv("PKGPROXY_AUTO_OFFLINE", "") // unset, as by `snap unset`

	want := hostnet.TriggerOff
	if runtime.GOOS == "linux" {
		want = hostnet.TriggerNetwork
	}

	if cmd := offlineWiringCmd(t); cmd.autoOffline != want {
		t.Errorf("-auto-offline is %q by default, want %q", cmd.autoOffline, want)
	}

	if cmd := offlineWiringCmd(t, "-auto-offline", "off"); cmd.autoOffline != hostnet.TriggerOff || cmd.hostSource != nil {
		t.Error("-auto-offline off did not turn it off")
	}

	t.Setenv("PKGPROXY_AUTO_OFFLINE", "off")

	if cmd := offlineWiringCmd(t); cmd.autoOffline != hostnet.TriggerOff || cmd.hostSource != nil {
		t.Error("PKGPROXY_AUTO_OFFLINE=off did not turn it off")
	}
}

// TestOfflineSwitchReachesEverySide builds every side the way RunFlag does
// and checks each one consults the command's own offline switch, and that
// what leaves for an upstream is refused while it is on. A handler that
// forgot Offline, Dial or the upstream transport fails here.
func TestOfflineSwitchReachesEverySide(t *testing.T) {
	cmd := offlineWiringCmd(t, "-offline")
	cmd.offlineSwitch.SetMode(cmd.offlineMode)

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	want := &cmd.offlineSwitch

	apt, err := cmd.newAptHandler(logger, nil)
	if err != nil {
		t.Fatal(err)
	}

	snap, err := cmd.newSnapHandler(logger, nil)
	if err != nil {
		t.Fatal(err)
	}

	gomod, err := cmd.newGoHandler(logger, nil)
	if err != nil {
		t.Fatal(err)
	}

	docker, err := cmd.newDockerHandler(logger, nil)
	if err != nil {
		t.Fatal(err)
	}

	lxd, _, err := cmd.newLxdHandler(logger, nil)
	if err != nil {
		t.Fatal(err)
	}

	if apt == nil || snap == nil || gomod == nil || docker == nil || lxd == nil {
		t.Fatal("a side is disabled by default; the test needs them all")
	}

	for name, got := range map[string]*offline.Switch{
		"apt": apt.Offline, "snap": snap.Offline, "go": gomod.Offline,
		"docker": docker.Offline, "lxd": lxd.Offline,
	} {
		if got != want {
			t.Errorf("%s handler's Offline = %p, want the command's switch %p", name, got, want)
		}
	}

	// Upstream traffic is refused, not merely labelled.
	req := httptest.NewRequest(http.MethodGet, "http://upstream.invalid/", nil)

	for name, rt := range map[string]http.RoundTripper{
		"snap": snap.Transport, "go": gomod.Transport,
		"docker": docker.Transport, "lxd": lxd.Transport,
		"command": cmd.upstreamTransport(),
	} {
		if rt == nil {
			t.Errorf("%s handler has no Transport", name)

			continue
		}

		if _, err := rt.RoundTrip(req); !errors.Is(err, offline.ErrOffline) { //nolint:bodyclose
			t.Errorf("%s transport RoundTrip error = %v, want ErrOffline", name, err)
		}
	}

	if apt.Dial == nil {
		t.Fatal("apt handler has no Dial")
	}

	if _, err := apt.Dial(context.Background(), "tcp", "upstream.invalid:443"); !errors.Is(err, offline.ErrOffline) {
		t.Errorf("apt Dial error = %v, want ErrOffline", err)
	}
}

// TestOfflineGatewayAndAdminShareTheSwitch checks the gateway answers a
// failed fetch with the offline 503 only while the switch is on, and that
// the admin API flips that same switch.
func TestOfflineGatewayAndAdminShareTheSwitch(t *testing.T) {
	cmd := offlineWiringCmd(t)
	gw := cmd.offlineGateway(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	admin := cmd.newAdminHandler(slog.New(slog.NewTextHandler(os.Stderr, nil)), nil)

	get := func() int {
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

		return rec.Code
	}

	if got := get(); got != http.StatusBadGateway {
		t.Errorf("online status = %d, want 502", got)
	}

	rec := httptest.NewRecorder()
	admin.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/pkgproxy/v1/offline", strings.NewReader(`{"mode":"offline"}`)))

	if rec.Code != http.StatusOK || !cmd.offlineSwitch.On() {
		t.Fatalf("admin PUT = %d, switch on = %v; want 200, true", rec.Code, cmd.offlineSwitch.On())
	}

	if got := get(); got != http.StatusServiceUnavailable {
		t.Errorf("offline status = %d, want 503", got)
	}
}
