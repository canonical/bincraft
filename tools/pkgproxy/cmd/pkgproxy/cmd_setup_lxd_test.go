// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/lxdprovision"
)

// shSyntaxCheck runs `sh -n` (a POSIX-sh syntax-only check, no execution)
// against script, skipping the test if sh isn't on PATH. Used to catch
// exactly the class of bug found live in gitlab.com/zygoon/pkgproxy#19: a
// single quote inside a value that ends up nested inside an outer
// single-quoted shell argument (there: aptHTTPSMirrorSedCmd's sed script,
// embedded in a curl -d '...' argument) breaks the outer quoting and the
// shell chokes on whatever follows — reproducible only by actually
// parsing the generated script, not by inspecting the Go source.
func shSyntaxCheck(t *testing.T, script string) {
	t.Helper()

	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available in this environment")
	}

	cmd := exec.Command(shPath, "-n")
	cmd.Stdin = strings.NewReader(script)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		t.Fatalf("sh -n rejected generated script: %v\nstderr: %s\nscript:\n%s", err, stderr.String(), script)
	}
}

// TestHTTPSRewriteHookScript_IsValidShell guards
// lxdprovision.HTTPSRewriteHookScript (the lxc.hook.pre-start script —
// see cmd_setup_lxd.go's lxdRawLxcConfig) itself, in isolation from
// however it later gets embedded (JSON, YAML).
func TestHTTPSRewriteHookScript_IsValidShell(t *testing.T) {
	shSyntaxCheck(t, lxdprovision.HTTPSRewriteHookScript)
}

// lxdScriptCases are the four piped "setup lxd"/"setup snapcraft"
// scripts: apply and undo, for a project's default profile and for the
// standalone profile.
var lxdScriptCases = []struct {
	name    string
	project string
	undo    bool
}{
	{name: "project", project: "snapcraft"},
	{name: "standalone", project: ""},
	{name: "project-undo", project: "snapcraft", undo: true},
	{name: "standalone-undo", project: "", undo: true},
}

// TestPrintLxdInstructions_PipedOutputIsValidShell parses the full piped
// (`| sh`) output of the -project and standalone paths, apply and undo,
// as a single POSIX-sh script — the same rigor that would have caught
// #19 automatically instead of only via a live `pkgproxyctl setup
// snapcraft | sh` run.
func TestPrintLxdInstructions_PipedOutputIsValidShell(t *testing.T) {
	for _, tc := range lxdScriptCases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer

			printLxdInstructions(context.Background(), &buf, ":3142", tc.project, tc.undo)
			shSyntaxCheck(t, buf.String())
		})
	}
}

// TestPrintLxdInstructions_PipedStartsWithSocketGuard checks that every
// piped script is one block (scriptBegin) that checks LXD's socket before
// doing anything else (gitlab.com/zygoon/pkgproxy#62).
func TestPrintLxdInstructions_PipedStartsWithSocketGuard(t *testing.T) {
	want := lxdSocketGuardScript(context.Background(), lxdSocketPath())

	for _, tc := range lxdScriptCases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer

			printLxdInstructions(context.Background(), &buf, ":3142", tc.project, tc.undo)

			lines := strings.SplitN(buf.String(), "\n", 3)
			if lines[0] != scriptBegin || lines[1] != want {
				t.Errorf("first lines = %q, want %q, then the LXD socket guard %q", lines[:2], scriptBegin, want)
			}

			if !strings.HasSuffix(buf.String(), "\n"+scriptEnd+"\n") {
				t.Errorf("the script does not end with %q:\n%s", scriptEnd, buf.String())
			}
		})
	}
}

// runSh runs script under sh with fakeBin first on PATH, skipping the
// test if sh isn't available.
func runSh(t *testing.T, script, fakeBin string) ([]byte, error) {
	t.Helper()

	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available in this environment")
	}

	cmd := exec.Command(shPath, "-c", script)

	cmd.Env = append(os.Environ(), "PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	return cmd.CombinedOutput()
}

// expectShellFailure fails the test unless err is exit code 1 and out
// has no "REACHED" (the guard did not let the script go on) but does
// contain wantMsg.
func expectShellFailure(t *testing.T, out []byte, err error, wantMsg string) {
	t.Helper()

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("script exit = %v, want exit code 1; output:\n%s", err, out)
	}

	if strings.Contains(string(out), "REACHED") {
		t.Errorf("script did not stop; output:\n%s", out)
	}

	if !strings.Contains(string(out), wantMsg) {
		t.Errorf("script output missing %q; got:\n%s", wantMsg, out)
	}
}

// TestLxdSocketGuardScript_Behaviour runs lxdSocketGuardScript under a
// real sh, not just matching its text: a socket the user can connect to
// passes, one they cannot (or a missing one) stops the script with the
// lxd group explanation. A quoting mistake that made the guard a silent
// no-op would pass a string match.
func TestLxdSocketGuardScript_Behaviour(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "it's.sock") // a quote, to exercise shellQuote

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("cannot listen on a UNIX socket here: %v", err)
	}

	t.Cleanup(func() { _ = ln.Close() })

	guard := func(path string) string {
		return lxdSocketGuardScript(context.Background(), path) + "; echo REACHED"
	}

	t.Run("writable", func(t *testing.T) {
		out, err := runSh(t, guard(sock), dir)
		if err != nil || !strings.Contains(string(out), "REACHED") {
			t.Fatalf("guard blocked a writable socket: err = %v, output:\n%s", err, out)
		}
	})

	t.Run("missing", func(t *testing.T) {
		out, err := runSh(t, guard(filepath.Join(dir, "missing.sock")), dir)
		expectShellFailure(t, out, err, "lxd group")
	})

	t.Run("not-writable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can write to any socket")
		}

		if err := os.Chmod(sock, 0); err != nil {
			t.Fatal(err)
		}

		out, err := runSh(t, guard(sock), dir)
		expectShellFailure(t, out, err, "cannot use LXD at "+sock)
	})
}

// testLxdWorld is a fake LXD (writeFakeLxc) whose default and snapcraft
// projects put containers on lxdbr0.
var testLxdWorld = fakeLxdWorld{
	profiles: map[string]map[string]map[string]string{lxdDefaultProject: eth0On("lxdbr0"), snapcraftLXDProject: eth0On("lxdbr0")},
	networks: fakeNetworks,
}

// TestPrintLxdInstructions_PipedStopsWhenProvisioningFails runs the
// piped apply scripts, after their socket guard, with curl and lxc faked:
// when the admin POST fails (pkgproxy not running), the script must stop
// before any lxc or LXD API call points a profile at provisioning files
// that were never written.
func TestPrintLxdInstructions_PipedStopsWhenProvisioningFails(t *testing.T) {
	for _, tc := range lxdScriptCases {
		if tc.undo {
			continue
		}

		t.Run(tc.name, func(t *testing.T) {
			fakeBin := writeFakeLxc(t, testLxdWorld)
			if err := os.WriteFile(filepath.Join(fakeBin, "curl"), []byte("#!/bin/sh\necho 'curl: (7) Failed to connect' >&2\nexit 7\n"), 0o755); err != nil {
				t.Fatal(err)
			}

			var buf bytes.Buffer

			printLxdInstructions(context.Background(), &buf, ":3142", tc.project, false)

			script := withoutSocketGuard(buf.String())
			out, err := runSh(t, script, fakeBin)
			expectShellFailure(t, out, err, "Failed to connect")

			calls, _ := os.ReadFile(filepath.Join(fakeBin, "lxc.log"))
			for call := range strings.SplitSeq(strings.TrimSpace(string(calls)), "\n") {
				if !strings.HasPrefix(call, "project show ") && !strings.HasPrefix(call, "profile device ") && !strings.HasPrefix(call, "network ") {
					t.Errorf("lxc %s: ran after the admin POST failed", call)
				}
			}
		})
	}
}

// TestPrintLxdInstructions_PipedLxcCallsNameLocal runs the four piped
// scripts, after their socket guard, with curl and lxc faked, and checks
// that every lxc call names the local remote: the socket guard and the
// provisioning files are always on this machine, so an lxc call that
// followed the user's default remote instead would split the
// configuration between two servers (gitlab.com/zygoon/pkgproxy#67). The
// fake lxc (writeFakeLxc) fails "profile show" and lists a base instance,
// so that the create and delete branches run too.
func TestPrintLxdInstructions_PipedLxcCallsNameLocal(t *testing.T) {
	for _, tc := range lxdScriptCases {
		t.Run(tc.name, func(t *testing.T) {
			fakeBin := writeFakeLxc(t, testLxdWorld)
			log := filepath.Join(fakeBin, "lxc.log")

			var buf bytes.Buffer

			printLxdInstructions(context.Background(), &buf, ":3142", tc.project, tc.undo)

			script := withoutSocketGuard(buf.String())
			if out, err := runSh(t, script, fakeBin); err != nil {
				t.Fatalf("script failed: %v; output:\n%s", err, out)
			}

			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatalf("no lxc call was made: %v", err)
			}

			for call := range strings.SplitSeq(strings.TrimSpace(string(calls)), "\n") {
				if !strings.Contains(" "+call, " "+lxdLocalRemote) {
					t.Errorf("lxc %s: names no %s object", call, lxdLocalRemote)
				}
			}

			if tc.project != "" && !tc.undo && !strings.Contains(string(calls), "query -X PATCH -d ") {
				t.Errorf("the profile PATCH did not go through lxc query; lxc calls:\n%s", calls)
			}
		})
	}
}

// TestAddrPort_IPv6BracketNotation guards a real bug found by code
// review: a bare strings.Cut on the first ":" mis-parses IPv6
// bracket-notation addresses, since the colons inside "[::1]" are cut
// through before ever reaching the real host:port separator. addrPort is
// reused by lxdRemoteBaseURL to build the printed LXD remote URL from
// -lxd-tls-addr, which — unlike -addr historically — is realistically
// set to an explicit host:port an operator chose, IPv6 included.
func TestAddrPort_IPv6BracketNotation(t *testing.T) {
	tests := []struct {
		addr string
		want string
	}{
		{":3142", ":3142"},
		{"host:3142", ":3142"},
		{"[::1]:3143", ":3143"},
		{"[2001:db8::1]:3143", ":3143"},
		{"no-port-here", defaultListenAddr},
	}

	for _, tt := range tests {
		if got := addrPort(tt.addr); got != tt.want {
			t.Errorf("addrPort(%q) = %q, want %q", tt.addr, got, tt.want)
		}
	}
}

func TestCtlSetupLxd_Help(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName, lxdSetupSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl setup lxd [OPTIONS]

Print how to make LXD containers download apt packages, snaps and Go
modules through pkgproxy.

On a terminal it explains each step. Otherwise it prints only the
commands, ready to be piped to sh.

Available options:
  -addr string
    <TAB>pkgproxy's -addr; taken from the running pkgproxy when not given (default ":3142")
  -project string
    <TAB>LXD project whose default profile to change, such as "snapcraft"; without it a separate "pkgproxy" profile is made, to add to containers yourself
  -undo
    <TAB>print commands to undo this setup instead of applying it
`))
}

// TestCtlSetupLxd checks the whole piped script of the standalone
// profile: after the socket guard it asks LXD, through lxc on the local
// remote, for the bridge the default profile of the default project puts
// containers on, and uses its address in the provisioning request and
// the profile (gitlab.com/zygoon/pkgproxy#64). TestLxdBridgeDetect_Behaviour
// runs it.
func TestCtlSetupLxd(t *testing.T) {
	dir := noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, lxdSetupSubcommandName, "-addr", testAddr)

	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStderr(""),
		inv.ExpectStdoutTemplate(`<IGNORE>
{
[ -w '<VARIABLE lxdsock>' ] || { echo 'pkgproxyctl setup: cannot use LXD at <VARIABLE lxdsock>: add yourself to the lxd group (sudo usermod -aG lxd "$USER"), then log in again or run "newgrp lxd"' >&2; exit 1; }
project='default'
bridges=$(lxc profile device list local:default --project "$project" | while IFS= read -r dev; do
  [ "$(lxc profile device get local:default "$dev" type --project "$project")" = nic ] || continue
  net=$(lxc profile device get local:default "$dev" network --project "$project")
  [ -n "$net" ] || [ "$(lxc profile device get local:default "$dev" nictype --project "$project")" != bridged ] || net=$(lxc profile device get local:default "$dev" parent --project "$project")
  [ -n "$net" ] || continue
  show=$(lxc network show local:"$net" --project "$project" 2>/dev/null) || continue
  printf '%s\n' "$show" | grep -qx 'managed: true' && printf '%s\n' "$show" | grep -qx 'type: bridge' && printf '%s\n' "$net"
done | sort -u)
[ -n "$bridges" ] || { echo 'pkgproxyctl setup: cannot find the bridge LXD containers use: no nic of the default profile of project "default" is on a bridge LXD manages. Run "lxd init" to create one, or add a nic on one to that profile' >&2; exit 1; }
case "$bridges" in *[[:space:]]*) { echo 'pkgproxyctl setup: cannot choose the bridge LXD containers use: the nics of the default profile of project "default" are on different bridges LXD manages. Put them on one' >&2; exit 1; } ;; esac
addr=$(lxc network get local:"$bridges" ipv4.address --project "$project"); addr=${addr%%/*}
case "$addr" in ''|none) addr=$(lxc network get local:"$bridges" ipv6.address --project "$project"); addr=${addr%%/*}; host="[$addr]" ;; *) host=$addr ;; esac
case "$addr" in ''|none|*[!0-9A-Fa-f.:]*) { echo 'pkgproxyctl setup: cannot use the address of the bridge LXD containers use: give it an ipv4.address or ipv6.address with "lxc network set"' >&2; exit 1; } ;; esac
curl -sSf -o /dev/null --unix-socket <VARIABLE dir>/admin.sock -X POST http://localhost/pkgproxy/v1/lxd-provision -d '{"host": "'"${host}"'", "port": ":3142"}' || exit 1
lxc profile show local:pkgproxy >/dev/null 2>&1 || lxc profile create local:pkgproxy
lxc profile edit local:pkgproxy <<EOF
name: pkgproxy
description: Routes apt, snap, and go module traffic through a local pkgproxy instance
config:
    environment.GOPROXY: http://${host}:3142/go,direct
    environment.SNAPPY_FORCE_API_URL: http://${host}:3142
    raw.lxc: lxc.hook.pre-start = <VARIABLE dir>/lxd/https-rewrite-hook.sh
devices:
    pkgproxy-apt-conf:
        type: disk
        source: <VARIABLE dir>/lxd/apt-proxy.conf
        path: /etc/apt/apt.conf.d/99pkgproxy
    pkgproxy-snapd-conf:
        type: disk
        source: <VARIABLE dir>/lxd/snapd-proxy.conf
        path: /etc/systemd/system/snapd.service.d/pkgproxy.conf
EOF
}
`, map[string]string{"dir": dir, "lxdsock": lxdSocketPath()}))
}

// TestCtlSetupLxd_Project checks the whole piped script of -project: the
// bridge is the one of that project's default profile, or of the default
// project's while the project does not exist.
func TestCtlSetupLxd_Project(t *testing.T) {
	dir := noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, lxdSetupSubcommandName, "-project", "foo", "-addr", testAddr)

	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStderr(""),
		inv.ExpectStdoutTemplate(`<IGNORE>
{
[ -w '<VARIABLE lxdsock>' ] || { echo 'pkgproxyctl setup: cannot use LXD at <VARIABLE lxdsock>: add yourself to the lxd group (sudo usermod -aG lxd "$USER"), then log in again or run "newgrp lxd"' >&2; exit 1; }
project='foo'
lxc project show local:"$project" >/dev/null 2>&1 || project=default
bridges=$(lxc profile device list local:default --project "$project" | while IFS= read -r dev; do
  [ "$(lxc profile device get local:default "$dev" type --project "$project")" = nic ] || continue
  net=$(lxc profile device get local:default "$dev" network --project "$project")
  [ -n "$net" ] || [ "$(lxc profile device get local:default "$dev" nictype --project "$project")" != bridged ] || net=$(lxc profile device get local:default "$dev" parent --project "$project")
  [ -n "$net" ] || continue
  show=$(lxc network show local:"$net" --project "$project" 2>/dev/null) || continue
  printf '%s\n' "$show" | grep -qx 'managed: true' && printf '%s\n' "$show" | grep -qx 'type: bridge' && printf '%s\n' "$net"
done | sort -u)
[ -n "$bridges" ] || if [ "$project" = default ]; then { echo 'pkgproxyctl setup: cannot find the bridge LXD containers use: no nic of the default profile of project "default" is on a bridge LXD manages. Run "lxd init" to create one, or add a nic on one to that profile' >&2; exit 1; }; else { echo 'pkgproxyctl setup: cannot find the bridge LXD containers use: no nic of the default profile of project "foo" is on a bridge LXD manages. Run "lxd init" to create one, or add a nic on one to that profile' >&2; exit 1; }; fi
case "$bridges" in *[[:space:]]*) if [ "$project" = default ]; then { echo 'pkgproxyctl setup: cannot choose the bridge LXD containers use: the nics of the default profile of project "default" are on different bridges LXD manages. Put them on one' >&2; exit 1; }; else { echo 'pkgproxyctl setup: cannot choose the bridge LXD containers use: the nics of the default profile of project "foo" are on different bridges LXD manages. Put them on one' >&2; exit 1; }; fi ;; esac
addr=$(lxc network get local:"$bridges" ipv4.address --project "$project"); addr=${addr%%/*}
case "$addr" in ''|none) addr=$(lxc network get local:"$bridges" ipv6.address --project "$project"); addr=${addr%%/*}; host="[$addr]" ;; *) host=$addr ;; esac
case "$addr" in ''|none|*[!0-9A-Fa-f.:]*) { echo 'pkgproxyctl setup: cannot use the address of the bridge LXD containers use: give it an ipv4.address or ipv6.address with "lxc network set"' >&2; exit 1; } ;; esac
curl -sSf -o /dev/null --unix-socket <VARIABLE dir>/admin.sock -X POST http://localhost/pkgproxy/v1/lxd-provision -d '{"host": "'"${host}"'", "port": ":3142"}' || exit 1
if ! lxc project show local:foo >/dev/null 2>&1; then
  lxc project create local:foo || exit 1
  profile=$(lxc profile show local:default --project default) || exit 1
  printf '%s\n' "$profile" | lxc profile edit local:default --project foo || exit 1
fi
lxc list local: --project foo --format csv -c n | grep base-instance | xargs -r -I{} lxc delete --project foo -f local:{}
lxc query -X PATCH -d '{"config": {"environment.GOPROXY": "http://'"${host}"':3142/go,direct", "environment.SNAPPY_FORCE_API_URL": "http://'"${host}"':3142", "raw.lxc": "lxc.hook.pre-start = <VARIABLE dir>/lxd/https-rewrite-hook.sh"}, "devices": {"pkgproxy-apt-conf": {"type": "disk", "source": "<VARIABLE dir>/lxd/apt-proxy.conf", "path": "/etc/apt/apt.conf.d/99pkgproxy"}, "pkgproxy-snapd-conf": {"type": "disk", "source": "<VARIABLE dir>/lxd/snapd-proxy.conf", "path": "/etc/systemd/system/snapd.service.d/pkgproxy.conf"}}}' 'local:/1.0/profiles/default?project=foo'
}
`, map[string]string{"dir": dir, "lxdsock": lxdSocketPath()}))
}

// TestCtlSetupLxd_NonDefaultPort is gitlab.com/zygoon/pkgproxy#71: the
// standalone profile names the port of -addr, not the default 3142, in
// both the provisioning request and the profile's GOPROXY.
func TestCtlSetupLxd_NonDefaultPort(t *testing.T) {
	dir := noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, lxdSetupSubcommandName, "-addr", "192.0.2.1:8000")

	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStderr(""),
		inv.ExpectStdoutTemplate(`<IGNORE>
{
[ -w '<VARIABLE lxdsock>' ] || { echo 'pkgproxyctl setup: cannot use LXD at <VARIABLE lxdsock>: add yourself to the lxd group (sudo usermod -aG lxd "$USER"), then log in again or run "newgrp lxd"' >&2; exit 1; }
project='default'
bridges=$(lxc profile device list local:default --project "$project" | while IFS= read -r dev; do
  [ "$(lxc profile device get local:default "$dev" type --project "$project")" = nic ] || continue
  net=$(lxc profile device get local:default "$dev" network --project "$project")
  [ -n "$net" ] || [ "$(lxc profile device get local:default "$dev" nictype --project "$project")" != bridged ] || net=$(lxc profile device get local:default "$dev" parent --project "$project")
  [ -n "$net" ] || continue
  show=$(lxc network show local:"$net" --project "$project" 2>/dev/null) || continue
  printf '%s\n' "$show" | grep -qx 'managed: true' && printf '%s\n' "$show" | grep -qx 'type: bridge' && printf '%s\n' "$net"
done | sort -u)
[ -n "$bridges" ] || { echo 'pkgproxyctl setup: cannot find the bridge LXD containers use: no nic of the default profile of project "default" is on a bridge LXD manages. Run "lxd init" to create one, or add a nic on one to that profile' >&2; exit 1; }
case "$bridges" in *[[:space:]]*) { echo 'pkgproxyctl setup: cannot choose the bridge LXD containers use: the nics of the default profile of project "default" are on different bridges LXD manages. Put them on one' >&2; exit 1; } ;; esac
addr=$(lxc network get local:"$bridges" ipv4.address --project "$project"); addr=${addr%%/*}
case "$addr" in ''|none) addr=$(lxc network get local:"$bridges" ipv6.address --project "$project"); addr=${addr%%/*}; host="[$addr]" ;; *) host=$addr ;; esac
case "$addr" in ''|none|*[!0-9A-Fa-f.:]*) { echo 'pkgproxyctl setup: cannot use the address of the bridge LXD containers use: give it an ipv4.address or ipv6.address with "lxc network set"' >&2; exit 1; } ;; esac
curl -sSf -o /dev/null --unix-socket <VARIABLE dir>/admin.sock -X POST http://localhost/pkgproxy/v1/lxd-provision -d '{"host": "'"${host}"'", "port": ":8000"}' || exit 1
lxc profile show local:pkgproxy >/dev/null 2>&1 || lxc profile create local:pkgproxy
lxc profile edit local:pkgproxy <<EOF
name: pkgproxy
description: Routes apt, snap, and go module traffic through a local pkgproxy instance
config:
    environment.GOPROXY: http://${host}:8000/go,direct
    environment.SNAPPY_FORCE_API_URL: http://${host}:8000
    raw.lxc: lxc.hook.pre-start = <VARIABLE dir>/lxd/https-rewrite-hook.sh
devices:
    pkgproxy-apt-conf:
        type: disk
        source: <VARIABLE dir>/lxd/apt-proxy.conf
        path: /etc/apt/apt.conf.d/99pkgproxy
    pkgproxy-snapd-conf:
        type: disk
        source: <VARIABLE dir>/lxd/snapd-proxy.conf
        path: /etc/systemd/system/snapd.service.d/pkgproxy.conf
EOF
}
`, map[string]string{"dir": dir, "lxdsock": lxdSocketPath()}))
}

func TestCtlSetupLxd_Undo(t *testing.T) {
	dir := noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, lxdSetupSubcommandName, "-undo")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdoutTemplate(`<IGNORE>
{
[ -w '<VARIABLE lxdsock>' ] || { echo 'pkgproxyctl setup: cannot use LXD at <VARIABLE lxdsock>: add yourself to the lxd group (sudo usermod -aG lxd "$USER"), then log in again or run "newgrp lxd"' >&2; exit 1; }
if lxc profile show local:pkgproxy >/dev/null 2>&1; then lxc profile delete local:pkgproxy; fi
curl -sSf -o /dev/null --unix-socket <VARIABLE dir>/admin.sock -X DELETE http://localhost/pkgproxy/v1/lxd-provision
}
`, map[string]string{"dir": dir, "lxdsock": lxdSocketPath()}),
		inv.ExpectStderr(""))
}

func TestCtlSetupLxd_UndoProject(t *testing.T) {
	dir := noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, lxdSetupSubcommandName, "-undo", "-project", "foo")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdoutTemplate(`<IGNORE>
{
[ -w '<VARIABLE lxdsock>' ] || { echo 'pkgproxyctl setup: cannot use LXD at <VARIABLE lxdsock>: add yourself to the lxd group (sudo usermod -aG lxd "$USER"), then log in again or run "newgrp lxd"' >&2; exit 1; }
if lxc project show local:foo >/dev/null 2>&1; then
  lxc profile unset local:default environment.GOPROXY --project foo
  lxc profile unset local:default environment.SNAPPY_FORCE_API_URL --project foo
  lxc profile unset local:default raw.lxc --project foo
  if lxc profile device get local:default pkgproxy-apt-conf type --project foo >/dev/null 2>&1; then lxc profile device remove local:default pkgproxy-apt-conf --project foo; fi
  if lxc profile device get local:default pkgproxy-snapd-conf type --project foo >/dev/null 2>&1; then lxc profile device remove local:default pkgproxy-snapd-conf --project foo; fi
fi
curl -sSf -o /dev/null --unix-socket <VARIABLE dir>/admin.sock -X DELETE http://localhost/pkgproxy/v1/lxd-provision
}
`, map[string]string{"dir": dir, "lxdsock": lxdSocketPath()}),
		inv.ExpectStderr(""))
}
