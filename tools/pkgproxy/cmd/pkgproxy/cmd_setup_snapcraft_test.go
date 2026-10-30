// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/lxdprovision"
)

// TestSnapcraftLXDProject_PipedContainsExpectedCommands verifies that
// "setup snapcraft" instructions, which are printLxdInstructions' -project
// branch hardwired to snapcraftLXDProject (see cmd_setup_snapcraft.go), emit
// only executable shell commands when stdout is not a TTY (piped output),
// and that those commands target the well-known "snapcraft" LXD project.
// The rendered lxc query PATCH must reference
// /1.0/profiles/default?project=snapcraft, and the cleanup command must grep
// for base-instance containers in that same project.
func TestSnapcraftLXDProject_PipedContainsExpectedCommands(t *testing.T) {
	var buf bytes.Buffer

	printLxdInstructions(context.Background(), &buf, ":3142", snapcraftLXDProject, false)

	out := buf.String()

	for _, want := range []string{
		"lxc list local: --project snapcraft",
		"grep base-instance",
		`curl -sSf -o /dev/null --unix-socket`,
		"' || exit 1\n",
		`'local:/1.0/profiles/default?project=snapcraft'`,
		`"raw.lxc"`,
		"lxc.hook.pre-start = " + lxdprovision.HTTPSRewriteHookPath(),
		"-X POST http://localhost/pkgproxy/v1/lxd-provision",
		defaultAdminSocketPath(),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("piped output missing %q; got:\n%s", want, out)
		}
	}

	// The apt/snapd/hook-script content itself is now written server-side
	// by pkgproxy's own admin API (internal/lxdprovision), not shell
	// commands in the piped output — this must never regress back to
	// writing files (and needing root) directly.
	if strings.Contains(out, "cat >") || strings.Contains(out, "chmod +x") {
		t.Errorf("piped output should delegate provisioning-file writes to the admin API, not write them directly; got:\n%s", out)
	}

	// Piped mode must not include the human-friendly guidance header.
	if strings.Contains(out, "To make LXD containers") {
		t.Errorf("piped output should only contain executable commands, not guidance prose; got:\n%s", out)
	}
}

// TestSnapcraftLXDProject_UndoPipedUnsetsConfigKeys verifies that "setup
// snapcraft -undo" emits "lxc profile unset"/"lxc profile device remove"
// commands targeting the well-known "snapcraft" project's default profile,
// and none of the apply-mode PATCH/cleanup commands.
func TestSnapcraftLXDProject_UndoPipedUnsetsConfigKeys(t *testing.T) {
	var buf bytes.Buffer

	printLxdInstructions(context.Background(), &buf, "", snapcraftLXDProject, true)

	out := buf.String()

	for _, want := range []string{
		"lxc profile unset local:default environment.GOPROXY --project snapcraft",
		"lxc profile unset local:default raw.lxc --project snapcraft",
		"if lxc profile device get local:default " + lxdAptDeviceName + " type --project snapcraft >/dev/null 2>&1; then lxc profile device remove local:default " + lxdAptDeviceName + " --project snapcraft; fi",
		"if lxc profile device get local:default " + lxdSnapdDeviceName + " type --project snapcraft >/dev/null 2>&1; then lxc profile device remove local:default " + lxdSnapdDeviceName + " --project snapcraft; fi",
		"-X DELETE http://localhost/pkgproxy/v1/lxd-provision",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("undo output missing %q; got:\n%s", want, out)
		}
	}

	if strings.Contains(out, "-X PATCH") || strings.Contains(out, "base-instance") {
		t.Errorf("undo output should not contain apply-mode PATCH/cleanup commands; got:\n%s", out)
	}
}

// TestSnapcraftLXDProject_ProjectNameConstant verifies that snapcraftLXDProject
// is "snapcraft" and that it's referenced correctly in the generated commands.
func TestSnapcraftLXDProject_ProjectNameConstant(t *testing.T) {
	if snapcraftLXDProject != "snapcraft" {
		t.Errorf("snapcraftLXDProject = %q, want \"snapcraft\"", snapcraftLXDProject)
	}

	var buf bytes.Buffer

	printLxdInstructions(context.Background(), &buf, ":3142", snapcraftLXDProject, false)

	out := buf.String()

	if !strings.Contains(out, "project=snapcraft") {
		t.Errorf("output should reference the snapcraft project; got:\n%s", out)
	}
}

func TestCtlSetupSnapcraft_Help(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName, snapcraftSetupSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl setup snapcraft [OPTIONS]

Print how to make the LXD build containers of snapcraft download through
pkgproxy.

On a terminal it explains each step. Otherwise it prints only the
commands, ready to be piped to sh.

Available options:
  -addr string
    <TAB>pkgproxy's -addr; taken from the running pkgproxy when not given (default ":3142")
  -undo
    <TAB>print commands to undo this setup instead of applying it
`))
}

// TestCtlSetupSnapcraft checks the whole piped script of setup snapcraft:
// the snapcraft project, whose default profile puts the build containers
// on their bridge (gitlab.com/zygoon/pkgproxy#64).
func TestCtlSetupSnapcraft(t *testing.T) {
	dir := noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, snapcraftSetupSubcommandName, "-addr", testAddr)

	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStderr(""),
		inv.ExpectStdoutTemplate(`<IGNORE>
{
[ -w '<VARIABLE lxdsock>' ] || { echo 'pkgproxyctl setup: cannot use LXD at <VARIABLE lxdsock>: add yourself to the lxd group (sudo usermod -aG lxd "$USER"), then log in again or run "newgrp lxd"' >&2; exit 1; }
project='snapcraft'
lxc project show local:"$project" >/dev/null 2>&1 || project=default
bridges=$(lxc profile device list local:default --project "$project" | while IFS= read -r dev; do
  [ "$(lxc profile device get local:default "$dev" type --project "$project")" = nic ] || continue
  net=$(lxc profile device get local:default "$dev" network --project "$project")
  [ -n "$net" ] || [ "$(lxc profile device get local:default "$dev" nictype --project "$project")" != bridged ] || net=$(lxc profile device get local:default "$dev" parent --project "$project")
  [ -n "$net" ] || continue
  show=$(lxc network show local:"$net" --project "$project" 2>/dev/null) || continue
  printf '%s\n' "$show" | grep -qx 'managed: true' && printf '%s\n' "$show" | grep -qx 'type: bridge' && printf '%s\n' "$net"
done | sort -u)
[ -n "$bridges" ] || if [ "$project" = default ]; then { echo 'pkgproxyctl setup: cannot find the bridge LXD containers use: no nic of the default profile of project "default" is on a bridge LXD manages. Run "lxd init" to create one, or add a nic on one to that profile' >&2; exit 1; }; else { echo 'pkgproxyctl setup: cannot find the bridge LXD containers use: no nic of the default profile of project "snapcraft" is on a bridge LXD manages. Run "lxd init" to create one, or add a nic on one to that profile' >&2; exit 1; }; fi
case "$bridges" in *[[:space:]]*) if [ "$project" = default ]; then { echo 'pkgproxyctl setup: cannot choose the bridge LXD containers use: the nics of the default profile of project "default" are on different bridges LXD manages. Put them on one' >&2; exit 1; }; else { echo 'pkgproxyctl setup: cannot choose the bridge LXD containers use: the nics of the default profile of project "snapcraft" are on different bridges LXD manages. Put them on one' >&2; exit 1; }; fi ;; esac
addr=$(lxc network get local:"$bridges" ipv4.address --project "$project"); addr=${addr%%/*}
case "$addr" in ''|none) addr=$(lxc network get local:"$bridges" ipv6.address --project "$project"); addr=${addr%%/*}; host="[$addr]" ;; *) host=$addr ;; esac
case "$addr" in ''|none|*[!0-9A-Fa-f.:]*) { echo 'pkgproxyctl setup: cannot use the address of the bridge LXD containers use: give it an ipv4.address or ipv6.address with "lxc network set"' >&2; exit 1; } ;; esac
curl -sSf -o /dev/null --unix-socket <VARIABLE dir>/admin.sock -X POST http://localhost/pkgproxy/v1/lxd-provision -d '{"host": "'"${host}"'", "port": ":3142"}' || exit 1
if ! lxc project show local:snapcraft >/dev/null 2>&1; then
  lxc project create local:snapcraft || exit 1
  profile=$(lxc profile show local:default --project default) || exit 1
  printf '%s\n' "$profile" | lxc profile edit local:default --project snapcraft || exit 1
fi
lxc list local: --project snapcraft --format csv -c n | grep base-instance | xargs -r -I{} lxc delete --project snapcraft -f local:{}
lxc query -X PATCH -d '{"config": {"environment.GOPROXY": "http://'"${host}"':3142/go,direct", "environment.SNAPPY_FORCE_API_URL": "http://'"${host}"':3142", "raw.lxc": "lxc.hook.pre-start = <VARIABLE dir>/lxd/https-rewrite-hook.sh"}, "devices": {"pkgproxy-apt-conf": {"type": "disk", "source": "<VARIABLE dir>/lxd/apt-proxy.conf", "path": "/etc/apt/apt.conf.d/99pkgproxy"}, "pkgproxy-snapd-conf": {"type": "disk", "source": "<VARIABLE dir>/lxd/snapd-proxy.conf", "path": "/etc/systemd/system/snapd.service.d/pkgproxy.conf"}}}' 'local:/1.0/profiles/default?project=snapcraft'
}
`, map[string]string{"dir": dir, "lxdsock": lxdSocketPath()}))
}

func TestCtlSetupSnapcraft_Undo(t *testing.T) {
	dir := noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, snapcraftSetupSubcommandName, "-undo")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdoutTemplate(`<IGNORE>
{
[ -w '<VARIABLE lxdsock>' ] || { echo 'pkgproxyctl setup: cannot use LXD at <VARIABLE lxdsock>: add yourself to the lxd group (sudo usermod -aG lxd "$USER"), then log in again or run "newgrp lxd"' >&2; exit 1; }
if lxc project show local:snapcraft >/dev/null 2>&1; then
  lxc profile unset local:default environment.GOPROXY --project snapcraft
  lxc profile unset local:default environment.SNAPPY_FORCE_API_URL --project snapcraft
  lxc profile unset local:default raw.lxc --project snapcraft
  if lxc profile device get local:default pkgproxy-apt-conf type --project snapcraft >/dev/null 2>&1; then lxc profile device remove local:default pkgproxy-apt-conf --project snapcraft; fi
  if lxc profile device get local:default pkgproxy-snapd-conf type --project snapcraft >/dev/null 2>&1; then lxc profile device remove local:default pkgproxy-snapd-conf --project snapcraft; fi
fi
curl -sSf -o /dev/null --unix-socket <VARIABLE dir>/admin.sock -X DELETE http://localhost/pkgproxy/v1/lxd-provision
}
`, map[string]string{"dir": dir, "lxdsock": lxdSocketPath()}),
		inv.ExpectStderr(""))
}

// TestCtlSetupSnapcraft_CreatesMissingProject runs the piped script of
// setup snapcraft under the test shells with a fake lxc. On a machine
// where snapcraft never ran, the snapcraft project does not exist and the
// PATCH of its default profile failed with "Project not found": the
// script creates it as craft-providers does, with a copy of the default
// project's default profile, before the PATCH. A project that exists is
// left alone apart from the PATCH.
func TestCtlSetupSnapcraft_CreatesMissingProject(t *testing.T) {
	// setup snapcraft, and setup lxd for the project of another craft
	// tool, which craft-providers creates the same way.
	for project, argv := range map[string][]string{
		snapcraftLXDProject:  {snapcraftSetupSubcommandName},
		"rockcraft":          {lxdSetupSubcommandName, "-project", "rockcraft"},
		charmcraftLXDProject: {charmcraftSetupSubcommandName},
	} {
		t.Run(project, func(t *testing.T) { testCreatesMissingProject(t, project, argv) })
	}
}

func testCreatesMissingProject(t *testing.T, project string, argv []string) {
	noDaemon(t)

	inv := invoke(t, append(append([]string{ctlName, setupSubcommandName}, argv...), "-addr", testAddr)...)
	check(t, inv.ExpectExitCode(0), inv.ExpectStderr(""))

	script := withoutSocketGuard(inv.Stdout.String()) // there is no LXD socket

	for _, tc := range []struct {
		name     string
		profiles map[string]map[string]map[string]string
		created  bool
	}{{
		name:     "missing",
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: eth0On("lxdbr0")},
		created:  true,
	}, {
		name: "existing",
		profiles: map[string]map[string]map[string]string{
			lxdDefaultProject: eth0On("lxdbr0"),
			project:           eth0On("lxdbr0"),
		},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			for _, shell := range testShells(t) {
				t.Run(filepath.Base(shell), func(t *testing.T) {
					dir := writeFakeLxc(t, fakeLxdWorld{profiles: tc.profiles, networks: fakeNetworks})

					if out, err := runScriptIn(shell, script, dir); err != nil || len(out) != 0 {
						t.Fatalf("script failed (%v) or printed:\n%s", err, out)
					}

					checkFakeLxdWrites(t, dir, project, "10.205.76.1")

					logData, err := os.ReadFile(filepath.Join(dir, "lxc.log"))
					if err != nil {
						t.Fatal(err)
					}

					log := string(logData)
					create := strings.Index(log, "project create local:"+project+"\n")
					edit := strings.Index(log, "profile edit local:default --project "+project+"\n")
					patch := strings.Index(log, "query -X PATCH")
					edited, _ := os.ReadFile(filepath.Join(dir, "edited-"+project+".yaml"))

					if !tc.created {
						if create >= 0 || edit >= 0 || len(edited) != 0 {
							t.Errorf("the script changed the existing project beyond the PATCH; lxc calls:\n%s", log)
						}

						return
					}

					if create < 0 || edit < create || patch < edit {
						t.Errorf("want project create, then profile edit, then the PATCH; lxc calls:\n%s", log)
					}

					if want := "description: Default LXD profile of project default\nname: default\n"; string(edited) != want {
						t.Errorf("the %s project's default profile = %q, want the default project's %q", project, edited, want)
					}
				})
			}
		})
	}
}

// TestCtlSetupCraftTools checks that "setup rockcraft" and "setup
// charmcraft" are "setup lxd -project" for the project the tool builds in,
// apply and undo, as "setup snapcraft" is for snapcraft.
func TestCtlSetupCraftTools(t *testing.T) {
	noDaemon(t)

	for name, project := range map[string]string{
		snapcraftSetupSubcommandName:  snapcraftLXDProject,
		rockcraftSetupSubcommandName:  rockcraftLXDProject,
		charmcraftSetupSubcommandName: charmcraftLXDProject,
	} {
		for _, undo := range [][]string{nil, {"-undo"}} {
			tool := invoke(t, append([]string{ctlName, setupSubcommandName, name, "-addr", testAddr}, undo...)...)
			lxd := invoke(t, append([]string{ctlName, setupSubcommandName, lxdSetupSubcommandName, "-project", project, "-addr", testAddr}, undo...)...)
			check(t, tool.ExpectExitCode(0), tool.ExpectStderr(""))

			if tool.Stdout.String() != lxd.Stdout.String() {
				t.Errorf("setup %s %v differs from setup lxd -project %s:\n%s\nwant:\n%s", name, undo, project, tool.Stdout.String(), lxd.Stdout.String())
			}
		}
	}
}

// TestCtlSetupSnapcraft_UndoBeforeSetup runs the piped undo of setup
// snapcraft under the test shells with a fake lxc. On a machine where
// snapcraft never ran there is no snapcraft project, and every lxc command
// on it fails with "Project not found": the undo must leave LXD alone and
// print nothing. With the project there, it clears what setup set.
func TestCtlSetupSnapcraft_UndoBeforeSetup(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, snapcraftSetupSubcommandName, "-undo", "-addr", testAddr)
	check(t, inv.ExpectExitCode(0), inv.ExpectStderr(""))

	script := withoutSocketGuard(inv.Stdout.String()) // there is no LXD socket

	for name, profiles := range map[string]map[string]map[string]map[string]string{
		"missing":  {lxdDefaultProject: eth0On("lxdbr0")},
		"existing": {lxdDefaultProject: eth0On("lxdbr0"), snapcraftLXDProject: eth0On("lxdbr0")},
	} {
		t.Run(name, func(t *testing.T) {
			for _, shell := range testShells(t) {
				t.Run(filepath.Base(shell), func(t *testing.T) {
					dir := writeFakeLxc(t, fakeLxdWorld{profiles: profiles, networks: fakeNetworks})

					if out, err := runScriptIn(shell, script, dir); err != nil || len(out) != 0 {
						t.Fatalf("undo failed (%v) or printed:\n%s", err, out)
					}

					logData, err := os.ReadFile(filepath.Join(dir, "lxc.log"))
					if err != nil {
						t.Fatal(err)
					}

					unset := strings.Contains(string(logData), "profile unset local:default "+configKeyGoProxy+" --project "+snapcraftLXDProject+"\n")
					if want := name == "existing"; unset != want {
						t.Errorf("profile unset run: %v, want %v; lxc calls:\n%s", unset, want, logData)
					}
				})
			}
		})
	}
}
