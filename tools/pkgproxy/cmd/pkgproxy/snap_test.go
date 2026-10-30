// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gitlab.com/zygoon/go-cmdr/cmdtest"

	"gitlab.com/zygoon/pkgproxy/internal/adminapi"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

// Paths of the snap's scripts and of the settings table, relative to this
// package.
const (
	pkgproxyEnvPath   = "../../snap/local/bin/pkgproxy-env"
	configureHookPath = "../../snap/hooks/configure"
	deploymentDocPath = "../../DEPLOYMENT.md"
)

// notSnapOptions are the daemon flags that are deliberately not snap
// options, each with the reason. Every other flag must be listed in
// pkgproxy-env and documented in DEPLOYMENT.md's settings table, so that a
// new flag is either made a snap option or added here with a reason, and
// cannot be forgotten silently, the way offline-mode once was.
var notSnapOptions = map[string]string{
	"cache-dir":                   "pinned on the snap's command line, which beats the environment",
	"content-socket-path":         "pinned on the snap's command line",
	"lxd-tls-content-socket-path": "pinned on the snap's command line",
	"socket-path":                 "replaces the TCP listener the snap's interfaces and setup commands rely on",
	"lxd-tls-socket-path":         "replaces the TCP listener the snap's interfaces and setup commands rely on",
	"stats-socket-path":           "pkgproxyctl in the snap finds the socket at its default path",
	"admin-socket-path":           "pkgproxyctl and the configure hook find the socket at its default path",
	"check-config":                "a one-shot action of the configure hook, not a setting",
	"offline":                     "shorthand for -offline-mode; the snap has only offline-mode",
	"snap-store-url":              "not offered yet: pointing snapd's cache elsewhere is not a supported setup",
	"snap-external-url":           "not offered yet: derived from each request's Host header",
	"go-upstream":                 "not offered yet",
	"go-base-path":                "not offered yet: the setup commands assume the default",
	"go-sumdb":                    "not offered yet",
	"docker-upstream":             "not offered yet",
	"lxd-remote":                  "not offered yet: a repeated flag, which one variable cannot express",
	"lxd-base-path":               "not offered yet: the setup commands assume the default",
}

// pkgproxyEnvKeys returns the snap option keys pkgproxy-env maps.
func pkgproxyEnvKeys(t *testing.T) []string {
	t.Helper()

	f, err := os.Open(pkgproxyEnvPath)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	var keys []string

	inList := false

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())

		switch {
		case line == `for key in \`:
			inList = true
		case line == "do":
			inList = false
		case inList:
			keys = append(keys, strings.TrimSpace(strings.TrimSuffix(line, `\`)))
		}
	}

	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}

	if len(keys) == 0 {
		t.Fatalf("found no keys in %s", pkgproxyEnvPath)
	}

	return keys
}

// deploymentSettings returns the options in DEPLOYMENT.md's settings table.
func deploymentSettings(t *testing.T) []string {
	t.Helper()

	data, err := os.ReadFile(deploymentDocPath)
	if err != nil {
		t.Fatal(err)
	}

	var opts []string

	for line := range strings.Lines(string(data)) {
		rest, ok := strings.CutPrefix(line, "| `")
		if !ok {
			continue
		}

		if name, _, ok := strings.Cut(rest, "` |"); ok {
			opts = append(opts, name)
		}
	}

	return opts
}

// daemonFlags returns the names of the daemon's flags, as -help lists them.
func daemonFlags(t *testing.T) []string {
	t.Helper()

	inv := invoke(t, appName, "-help")

	var flags []string

	for line := range strings.Lines(inv.Stderr.String()) {
		rest, ok := strings.CutPrefix(line, "  -")
		if !ok {
			continue
		}

		name, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
		flags = append(flags, name)
	}

	if len(flags) == 0 {
		t.Fatalf("found no flags in -help: %s", inv.Stderr.String())
	}

	return flags
}

// TestSnapOptionsMatchFlags keeps pkgproxy-env's key list, the daemon's
// flags and DEPLOYMENT.md's settings table in step.
func TestSnapOptionsMatchFlags(t *testing.T) {
	keys := pkgproxyEnvKeys(t)
	documented := deploymentSettings(t)
	flags := daemonFlags(t)

	for _, key := range keys {
		if !slices.Contains(flags, key) {
			t.Errorf("pkgproxy-env maps %q, which is not a daemon flag", key)
		}

		if reason, ok := notSnapOptions[key]; ok {
			t.Errorf("pkgproxy-env maps %q, which is listed as not a snap option (%s)", key, reason)
		}

		if !slices.Contains(documented, key) {
			t.Errorf("snap option %q is not in DEPLOYMENT.md's settings table", key)
		}
	}

	for _, name := range flags {
		if _, ok := notSnapOptions[name]; !ok && !slices.Contains(keys, name) {
			t.Errorf("flag -%s is neither mapped by pkgproxy-env nor listed in notSnapOptions", name)
		}
	}

	for name := range notSnapOptions {
		if !slices.Contains(flags, name) {
			t.Errorf("notSnapOptions lists %q, which is not a daemon flag", name)
		}
	}

	for _, opt := range documented {
		if !slices.Contains(keys, opt) {
			t.Errorf("DEPLOYMENT.md documents %q, which pkgproxy-env does not map", opt)
		}
	}
}

// fakeSnapctl is a stand-in for snapctl: it keeps options as files, logs
// every call, and reports the daemon active or not.
const fakeSnapctl = `#!/bin/sh
printf '%s\n' "$*" >>"$FAKE_SNAPCTL/calls"
case "$1" in
get)
    cat "$FAKE_SNAPCTL/options/$2" 2>/dev/null || true
    ;;
set)
    if [ -e "$FAKE_SNAPCTL/fail-set" ]; then
        echo "error: snapd is away" >&2
        exit 1
    fi
    printf '%s' "${2#*=}" >"$FAKE_SNAPCTL/options/${2%%=*}"
    ;;
services)
    echo "Service            Startup  Current   Notes"
    if [ -e "$FAKE_SNAPCTL/active" ]; then
        echo "pkgproxy.pkgproxy  enabled  active    -"
    else
        echo "pkgproxy.pkgproxy  enabled  inactive  -"
    fi
    ;;
esac
`

// fakeSnap is a snap environment for the snap's scripts: $SNAP/bin holds
// the real pkgproxy-env and the test binary as pkgproxy and pkgproxyctl
// (see TestMain), and snapctl is fakeSnapctl.
type fakeSnap struct {
	snap, data, common, snapctl string
}

func newFakeSnap(t *testing.T) *fakeSnap {
	t.Helper()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	envScript, err := filepath.Abs(pkgproxyEnvPath)
	if err != nil {
		t.Fatal(err)
	}

	fs := &fakeSnap{snap: t.TempDir(), data: t.TempDir(), common: t.TempDir(), snapctl: t.TempDir()}
	bin := filepath.Join(fs.snap, "bin")
	fakeBin := filepath.Join(fs.snapctl, "bin")

	for _, dir := range []string{bin, fakeBin, filepath.Join(fs.snapctl, "options")} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for name, target := range map[string]string{"pkgproxy-env": envScript, appName: exe, ctlName: exe} {
		if err := os.Symlink(target, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(fakeBin, "snapctl"), []byte(fakeSnapctl), 0o755); err != nil { //nolint:gosec // an executable script
		t.Fatal(err)
	}

	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SNAP", fs.snap)
	t.Setenv("SNAP_DATA", fs.data)
	t.Setenv(snapCommonEnvVar, fs.common)
	t.Setenv(snapNameEnvVar, appName)
	t.Setenv("FAKE_SNAPCTL", fs.snapctl)
	t.Setenv("LC_ALL", "C")
	t.Setenv("LANGUAGE", "")

	return fs
}

// set sets a snap option, as snap set would before running the hook.
func (fs *fakeSnap) set(t *testing.T, key, value string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(fs.snapctl, "options", key), []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

// option returns a snap option as stored.
func (fs *fakeSnap) option(t *testing.T, key string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(fs.snapctl, "options", key))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	return string(data)
}

// flag creates or removes one of fakeSnapctl's marker files.
func (fs *fakeSnap) flag(t *testing.T, name string, on bool) {
	t.Helper()

	path := filepath.Join(fs.snapctl, name)
	if !on {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}

		return
	}

	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// calls returns, and forgets, the snapctl calls made so far.
func (fs *fakeSnap) calls(t *testing.T) []string {
	t.Helper()

	path := filepath.Join(fs.snapctl, "calls")

	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	_ = os.Remove(path)

	return strings.Fields(strings.ReplaceAll(string(data), " ", "_"))
}

// daemon serves the admin API on $SNAP_COMMON/admin.sock, as the daemon
// in the snap does, with the persistence the daemon has there.
func (fs *fakeSnap) daemon(t *testing.T, start offline.Mode) *offline.Switch {
	t.Helper()

	sw := new(offline.Switch)
	sw.SetMode(start)

	h := &adminapi.Handler{Offline: sw, OfflineStartMode: start, PersistOffline: offlineModePersister(os.Getenv)}
	if h.PersistOffline == nil {
		t.Fatal("no persistence in the snap")
	}

	ln, err := net.Listen("unix", filepath.Join(fs.common, defaultAdminSocketName))
	if err != nil {
		t.Fatal(err)
	}

	srv := &http.Server{Handler: h, ReadHeaderTimeout: time.Second}

	go func() { _ = srv.Serve(ln) }()

	t.Cleanup(func() { _ = srv.Close() })

	return sw
}

// runHook runs the configure hook, returning its combined output and
// whether it succeeded.
func (fs *fakeSnap) runHook(t *testing.T) (string, bool) {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "/bin/sh", configureHookPath).CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatal(err)
		}

		return string(out), false
	}

	return string(out), true
}

func TestPkgproxyEnv_MapsSnapOptions(t *testing.T) {
	fs := newFakeSnap(t)
	fs.set(t, "offline-mode", "store-overloaded")
	fs.set(t, "revalidate-ttl", "10m")
	fs.set(t, "offline", "true") // dropped before release: no longer mapped

	out, err := exec.CommandContext(t.Context(), "/bin/sh", pkgproxyEnvPath, "env").Output()
	if err != nil {
		t.Fatal(err)
	}

	var got []string

	for line := range strings.Lines(string(out)) {
		if strings.HasPrefix(line, envPrefix) {
			got = append(got, strings.TrimSpace(line))
		}
	}

	slices.Sort(got)

	if want := []string{"PKGPROXY_OFFLINE_MODE=store-overloaded", "PKGPROXY_REVALIDATE_TTL=10m"}; !slices.Equal(got, want) {
		t.Errorf("environment = %q, want %q", got, want)
	}
}

// TestConfigureHook_OfflineModeOnly checks that a change of offline-mode
// alone is switched in the running daemon, which keeps it, and does not
// restart it, while any other change does.
func TestConfigureHook_OfflineModeOnly(t *testing.T) {
	fs := newFakeSnap(t)
	fs.flag(t, "active", true)
	fs.set(t, "revalidate-ttl", "10m")
	sw := fs.daemon(t, offline.ModeNever)

	// Nothing applied yet, as after an upgrade to this hook: restart.
	if out, ok := fs.runHook(t); !ok {
		t.Fatalf("hook failed: %s", out)
	}

	if got := fs.calls(t); !slices.Contains(got, "restart_pkgproxy.pkgproxy") {
		t.Fatalf("first run: snapctl calls %q, want a restart", got)
	}

	fs.set(t, "offline-mode", "store-overloaded")

	if out, ok := fs.runHook(t); !ok {
		t.Fatalf("hook failed: %s", out)
	}

	got := fs.calls(t)
	if slices.Contains(got, "restart_pkgproxy.pkgproxy") {
		t.Errorf("offline-mode change: snapctl calls %q, want no restart", got)
	}

	// The daemon keeps the mode itself too, with the same value the hook
	// is committing: a write that runs no hook, so nothing loops.
	if !slices.Contains(got, "set_offline-mode=store-overloaded") {
		t.Errorf("offline-mode change: snapctl calls %q, want the daemon's set", got)
	}

	if m := sw.Mode(); m != offline.ModeStoreOverloaded {
		t.Errorf("mode = %s, want store-overloaded", m)
	}

	// Unsetting it goes back to never, still without a restart.
	fs.set(t, "offline-mode", "")

	if out, ok := fs.runHook(t); !ok {
		t.Fatalf("hook failed: %s", out)
	}

	if got := fs.calls(t); slices.Contains(got, "restart_pkgproxy.pkgproxy") {
		t.Errorf("offline-mode unset: snapctl calls %q, want no restart", got)
	}

	if m := sw.Mode(); m != offline.ModeNever {
		t.Errorf("mode = %s, want never", m)
	}

	// Any other change restarts, and does not switch the mode.
	fs.set(t, "offline-mode", "offline")
	fs.set(t, "revalidate-ttl", "20m")

	if out, ok := fs.runHook(t); !ok {
		t.Fatalf("hook failed: %s", out)
	}

	if got := fs.calls(t); !slices.Contains(got, "restart_pkgproxy.pkgproxy") || slices.Contains(got, "set_offline-mode=offline") {
		t.Errorf("other change: snapctl calls %q, want a restart and no switch", got)
	}

	if m := sw.Mode(); m != offline.ModeNever {
		t.Errorf("mode = %s, want never until the restart", m)
	}
}

// TestConfigureHook_NotRunning checks that the hook only validates while
// the daemon is stopped, and that the daemon, once started, counts as
// started with those settings.
func TestConfigureHook_NotRunning(t *testing.T) {
	fs := newFakeSnap(t)
	fs.set(t, "offline-mode", "offline")

	if out, ok := fs.runHook(t); !ok {
		t.Fatalf("hook failed: %s", out)
	}

	if got := fs.calls(t); slices.Contains(got, "restart_pkgproxy.pkgproxy") || slices.Contains(got, "set_offline-mode=offline") {
		t.Errorf("snapctl calls %q, want neither a restart nor a set", got)
	}

	// Started since, and switched back to never with pkgproxyctl.
	fs.flag(t, "active", true)
	sw := fs.daemon(t, offline.ModeNever)
	fs.set(t, "offline-mode", "store-overloaded")

	if out, ok := fs.runHook(t); !ok {
		t.Fatalf("hook failed: %s", out)
	}

	if got := fs.calls(t); slices.Contains(got, "restart_pkgproxy.pkgproxy") {
		t.Errorf("snapctl calls %q, want no restart", got)
	}

	if m := sw.Mode(); m != offline.ModeStoreOverloaded {
		t.Errorf("mode = %s, want store-overloaded", m)
	}
}

// TestConfigureHook_Invalid checks that an invalid value fails the hook,
// which makes snapd refuse the change, without touching the daemon.
func TestConfigureHook_Invalid(t *testing.T) {
	fs := newFakeSnap(t)
	fs.flag(t, "active", true)
	sw := fs.daemon(t, offline.ModeNever)
	fs.set(t, "offline-mode", "airplane")

	out, ok := fs.runHook(t)
	if ok {
		t.Fatal("hook accepted offline-mode=airplane")
	}

	if want := `PKGPROXY_OFFLINE_MODE="airplane": unknown offline mode "airplane"`; !strings.Contains(out, want) {
		t.Errorf("hook output %q, want it to contain %q", out, want)
	}

	if got := fs.calls(t); slices.Contains(got, "restart_pkgproxy.pkgproxy") {
		t.Errorf("snapctl calls %q, want no restart", got)
	}

	if m := sw.Mode(); m != offline.ModeNever {
		t.Errorf("mode = %s, want never", m)
	}
}

// TestConfigureHook_DaemonUnreachable checks that the hook restarts the
// daemon when it cannot switch the mode in it.
func TestConfigureHook_DaemonUnreachable(t *testing.T) {
	fs := newFakeSnap(t)
	fs.flag(t, "active", true)

	if out, ok := fs.runHook(t); !ok {
		t.Fatalf("hook failed: %s", out)
	}

	_ = fs.calls(t)
	fs.set(t, "offline-mode", "offline")

	if out, ok := fs.runHook(t); !ok {
		t.Fatalf("hook failed: %s", out)
	}

	if got := fs.calls(t); !slices.Contains(got, "restart_pkgproxy.pkgproxy") {
		t.Errorf("snapctl calls %q, want a restart", got)
	}
}

// TestCtlOffline_PersistsInSnap checks that a mode set with pkgproxyctl in
// the snap is kept as the offline-mode snap option.
func TestCtlOffline_PersistsInSnap(t *testing.T) {
	fs := newFakeSnap(t)
	sw := fs.daemon(t, offline.ModeNever)

	for _, tc := range []struct {
		args []string
		mode offline.Mode
	}{
		{[]string{offlineModeSubcommandName, "store-overloaded"}, offline.ModeStoreOverloaded},
		{[]string{offlineOnSubcommandName}, offline.ModeOffline},
		{[]string{offlineOffSubcommandName}, offline.ModeNever},
	} {
		argv := append([]string{ctlName, offlineSubcommandName}, tc.args...)

		inv := invoke(t, argv...)
		check(t,
			inv.ExpectExitCode(0),
			inv.ExpectStdout(cmdtest.CannedOutput("offline mode: \""+tc.mode.String()+"\"\n")),
			inv.ExpectStderr(""))

		if got, want := fs.calls(t), []string{"set_offline-mode=" + tc.mode.String()}; !slices.Equal(got, want) {
			t.Errorf("%v: snapctl calls %q, want %q", tc.args, got, want)
		}

		if got := fs.option(t, "offline-mode"); got != tc.mode.String() {
			t.Errorf("%v: offline-mode = %q, want %q", tc.args, got, tc.mode)
		}

		if m := sw.Mode(); m != tc.mode {
			t.Errorf("%v: mode = %s, want %s", tc.args, m, tc.mode)
		}
	}
}

// TestCtlOffline_PersistFails checks that a mode that cannot be kept still
// applies, and that pkgproxyctl says it was not kept.
func TestCtlOffline_PersistFails(t *testing.T) {
	fs := newFakeSnap(t)
	fs.flag(t, "fail-set", true)
	sw := fs.daemon(t, offline.ModeNever)

	inv := invoke(t, ctlName, offlineSubcommandName, offlineOnSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout("offline mode: \"offline\"\n"),
		inv.ExpectStderr("pkgproxyctl error: cannot persist the offline mode \"offline\": cannot set snap option offline-mode=offline: exit status 1: error: snapd is away; pkgproxy goes back to the mode \"never\" when it restarts\n"))

	if m := sw.Mode(); m != offline.ModeOffline {
		t.Errorf("mode = %s, want offline", m)
	}

	inv = invoke(t, ctlName, offlineSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(cmdtest.CannedOutput(`offline mode: "offline"
this lasts until pkgproxy restarts, which goes back to the mode "never": the mode could not be kept as the snap option "offline-mode"
`)),
		inv.ExpectStderr(""))
}

func TestOfflineModePersister(t *testing.T) {
	for name, want := range map[string]bool{"": false, "image-garden": false, appName: true} {
		got := offlineModePersister(func(key string) string {
			if key == snapNameEnvVar {
				return name
			}

			return ""
		}) != nil
		if got != want {
			t.Errorf("SNAP_NAME=%q: persists = %v, want %v", name, got, want)
		}
	}
}
