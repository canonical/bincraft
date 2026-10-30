// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gitlab.com/zygoon/go-cmdr/cmdtest"
)

// fakeLxdWorld is what the fake lxc of writeFakeLxc reports: the devices
// of each project's default profile (a project missing from it does not
// exist), and the networks every project sees.
type fakeLxdWorld struct {
	profiles map[string]map[string]map[string]string // project -> device -> key -> value
	networks map[string]fakeLxdNetwork
	remotes  map[string]string // remote name -> URL, as "lxc remote list" reports them
}

// fakeLxdNetwork is an LXD network as "lxc network show" and "lxc
// network get" report it.
type fakeLxdNetwork struct {
	typ     string
	managed bool
	config  map[string]string
}

// rootDisk is the root disk device of a default profile.
var rootDisk = map[string]string{"type": "disk", "path": "/", "pool": "default"}

// Networks as the lxc of a machine with LXD and Docker reports them:
// docker0 is a bridge, but LXD does not manage it, and reports no
// address for it.
var (
	fakeLxdbr0 = fakeLxdNetwork{typ: "bridge", managed: true, config: map[string]string{
		lxdKeyIPv4: "10.205.76.1/24", lxdKeyIPv6: "fd42:b7a6:c314:e61c::1/64",
	}}
	fakeLxdbr1   = fakeLxdNetwork{typ: "bridge", managed: true, config: map[string]string{lxdKeyIPv4: "10.99.0.1/24"}}
	fakeV6only   = fakeLxdNetwork{typ: "bridge", managed: true, config: map[string]string{lxdKeyIPv4: "none", lxdKeyIPv6: "fd42::1/64"}}
	fakeDocker0  = fakeLxdNetwork{typ: "bridge"}
	fakeEth0     = fakeLxdNetwork{typ: "physical"}
	fakeNetworks = map[string]fakeLxdNetwork{"lxdbr0": fakeLxdbr0, "lxdbr1": fakeLxdbr1, "v6br": fakeV6only, "docker0": fakeDocker0, "eth0": fakeEth0}
)

// eth0On returns a default profile with a root disk and an eth0 nic on
// network.
func eth0On(network string) map[string]map[string]string {
	return map[string]map[string]string{"root": rootDisk, "eth0": {"type": "nic", "name": "eth0", "network": network}}
}

// show renders n as "lxc network show" prints it: top-level keys, the
// config indented.
func (n fakeLxdNetwork) show(name string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "name: %s\ndescription: \"\"\ntype: %s\nmanaged: %t\nstatus: Created\nconfig:\n", name, n.typ, n.managed)

	keys := make([]string, 0, len(n.config))
	for k := range n.config {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	for _, k := range keys {
		fmt.Fprintf(&b, "  %s: %s\n", k, n.config[k])
	}

	b.WriteString("used_by: []\nlocations:\n- none\nproject: default\n")

	return b.String()
}

// fakeLxcScript answers the lxc calls the scripts make from the files
// writeFakeLxc lays out under $dir, logs every call to $dir/lxc.log, and
// keeps what the script writes: the standalone profile in
// $dir/profile.yaml, the PATCH body in $dir/patch.json. "lxc profile
// show" of the standalone profile fails, as for a missing profile, and
// "lxc list" names a base instance, so that the create and delete
// branches run too. "lxc profile create" reads a profile from its stdin
// when that is not a terminal, as the real one does, into
// $dir/created.yaml. "lxc project create" makes the project exist, "lxc
// profile show" of a project's default profile prints a profile naming
// the project, and "lxc profile edit" of one keeps it in
// $dir/edited-<project>.yaml. "lxc remote list", "add" and "remove"
// keep the remotes in $dir/remotes.csv, and refuse to remove a missing
// remote or add one that exists, as the real ones do.
const fakeLxcScript = `#!/bin/sh
d=%s
printf '%%s\n' "$*" >>"$d/lxc.log"
project=default prev=
for a; do [ "$prev" = --project ] && project=$a; prev=$a; done
case "$1 $2" in
"project show") [ -d "$d/profiles/${3#local:}" ]; exit ;;
"project create") mkdir "$d/profiles/${3#local:}"; exit ;;
"profile device")
  [ -d "$d/profiles/$project" ] || { echo 'Error: Project not found' >&2; exit 1; }
  case $3 in
  list) ls "$d/profiles/$project" ;;
  get) cat "$d/profiles/$project/$5/$6" 2>/dev/null ;;
  esac
  exit 0 ;;
"network show") cat "$d/networks/${3#local:}/show" 2>/dev/null || { echo 'Error: Network not found' >&2; exit 1; }; exit 0 ;;
"network get") cat "$d/networks/${3#local:}/$4" 2>/dev/null; exit 0 ;;
"profile show")
  [ "$3" = local:default ] && [ -d "$d/profiles/$project" ] || exit 1
  printf 'description: Default LXD profile of project %%s\nname: default\n' "$project"; exit 0 ;;
"profile create") [ -t 0 ] || cat >"$d/created.yaml"; exit 0 ;;
"profile edit")
  if [ "$3" = local:default ]; then cat >"$d/edited-$project.yaml"; else cat >"$d/profile.yaml"; fi
  exit 0 ;;
"query -X") printf '%%s' "$5" >"$d/patch.json"; exit 0 ;;
"remote list") cat "$d/remotes.csv" 2>/dev/null; exit 0 ;;
"remote remove")
  grep -q "^$3," "$d/remotes.csv" 2>/dev/null || { echo "Error: Remote $3 doesn't exist" >&2; exit 1; }
  grep -v "^$3," "$d/remotes.csv" >"$d/remotes.new"; mv "$d/remotes.new" "$d/remotes.csv"; exit 0 ;;
"remote add")
  grep -q "^$3," "$d/remotes.csv" 2>/dev/null && { echo "Error: Remote $3 exists" >&2; exit 1; }
  printf '%%s,%%s,simplestreams,none,YES,NO,NO\n' "$3" "$4" >>"$d/remotes.csv"; exit 0 ;;
"list "*) echo snapcraft-base-instance-1; exit 0 ;;
esac
exit 0
`

// fakeCurlScript keeps the body of the admin POST in $dir/post.json, and
// writes "certificate" to the file named with -o.
const fakeCurlScript = `#!/bin/sh
while [ $# -gt 0 ]; do
  [ "$1" = -d ] && printf '%%s' "$2" >%[1]s/post.json
  [ "$1" = -o ] && [ "$2" != /dev/null ] && echo certificate >"$2"
  shift
done
exit 0
`

// writeFakeLxc writes a fake lxc and curl answering from world into a
// new directory, and returns it: put it first on PATH.
func writeFakeLxc(t *testing.T, world fakeLxdWorld) string {
	t.Helper()

	dir := t.TempDir()

	write := func(path, content string, mode os.FileMode) {
		t.Helper()

		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}

	for project, devices := range world.profiles {
		if err := os.MkdirAll(filepath.Join(dir, "profiles", project), 0o755); err != nil {
			t.Fatal(err)
		}

		for dev, keys := range devices {
			for k, v := range keys {
				write(filepath.Join(dir, "profiles", project, dev, k), v+"\n", 0o644)
			}
		}
	}

	for name, n := range world.networks {
		write(filepath.Join(dir, "networks", name, "show"), n.show(name), 0o644)

		for k, v := range n.config {
			write(filepath.Join(dir, "networks", name, k), v+"\n", 0o644)
		}
	}

	if len(world.remotes) > 0 {
		names := make([]string, 0, len(world.remotes))
		for name := range world.remotes {
			names = append(names, name)
		}

		sort.Strings(names)

		var csv strings.Builder
		for _, name := range names {
			fmt.Fprintf(&csv, "%s,%s,simplestreams,none,YES,NO,NO\n", name, world.remotes[name])
		}

		write(filepath.Join(dir, "remotes.csv"), csv.String(), 0o644)
	}

	write(filepath.Join(dir, "lxc"), fmt.Sprintf(fakeLxcScript, shellQuote(dir)), 0o755)
	write(filepath.Join(dir, "curl"), fmt.Sprintf(fakeCurlScript, shellQuote(dir)), 0o755)

	return dir
}

// withoutSocketGuard returns a piped LXD script without its socket guard,
// the line after scriptBegin, so that it runs where there is no LXD socket.
func withoutSocketGuard(script string) string {
	lines := strings.SplitN(script, "\n", 3)

	return lines[0] + "\n" + lines[2]
}

// testShells returns the shells to run scripts under: sh, dash when it is
// installed, since Debian and Ubuntu run sh scripts with it, and bash,
// which reads a script piped to it a byte at a time (dash reads what the
// pipe holds), so that a command reading its stdin would take the rest of
// a script that is not one block (see scriptBegin).
func testShells(t *testing.T) []string {
	t.Helper()

	var shells []string

	for _, name := range []string{"sh", "dash", "bash"} {
		if path, err := exec.LookPath(name); err == nil {
			shells = append(shells, path)
		}
	}

	if len(shells) == 0 {
		t.Skip("sh not available in this environment")
	}

	return shells
}

// runScriptIn runs script under shell with fakeBin first on PATH.
func runScriptIn(shell, script, fakeBin string) ([]byte, error) {
	cmd := exec.Command(shell, "-c", script)

	cmd.Env = append(os.Environ(), "PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	return cmd.CombinedOutput()
}

// TestLxdBridgeDetect_Behaviour runs the piped apply scripts of "setup
// lxd", "setup lxd -project" and "setup snapcraft", after their socket
// guard, under a real sh and dash with a fake lxc, and checks which
// address reaches the admin POST and the profile, or that the script
// stops before changing anything (gitlab.com/zygoon/pkgproxy#64).
func TestLxdBridgeDetect_Behaviour(t *testing.T) {
	const (
		msgNone     = "cannot find the bridge LXD containers use: no nic of the default profile of project %q is on a bridge LXD manages"
		msgSeveral  = "cannot choose the bridge LXD containers use: the nics of the default profile of project %q are on different bridges LXD manages"
		msgNoAddr   = "cannot use the address of the bridge LXD containers use"
		v4          = "10.205.76.1"
		snapProject = snapcraftLXDProject
	)

	for _, tc := range []struct {
		name     string
		argv     []string // after "pkgproxyctl setup"
		project  string   // the project the PATCH goes to, "" for the standalone profile
		profiles map[string]map[string]map[string]string
		networks map[string]fakeLxdNetwork
		want     string // the host that reaches pkgproxy, or ""
		wantMsg  string // when want is "": what the script stops with
	}{{
		name:     "standalone-ipv4",
		argv:     []string{lxdSetupSubcommandName},
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: eth0On("lxdbr0")},
		want:     v4,
	}, {
		name:     "standalone-ipv6-only",
		argv:     []string{lxdSetupSubcommandName},
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: eth0On("v6br")},
		want:     "[fd42::1]",
	}, {
		name: "standalone-bridged-parent",
		argv: []string{lxdSetupSubcommandName},
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: {
			"root": rootDisk, "eth0": {"type": "nic", "nictype": "bridged", "parent": "lxdbr1"},
		}},
		want: "10.99.0.1",
	}, {
		name: "standalone-two-nics-one-bridge",
		argv: []string{lxdSetupSubcommandName},
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: {
			"root": rootDisk, "eth0": {"type": "nic", "network": "lxdbr0"}, "eth1": {"type": "nic", "nictype": "bridged", "parent": "lxdbr0"},
		}},
		want: v4,
	}, {
		name: "standalone-docker0-only",
		argv: []string{lxdSetupSubcommandName},
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: {
			"root": rootDisk, "eth0": {"type": "nic", "nictype": "bridged", "parent": "docker0"},
		}},
		wantMsg: fmt.Sprintf(msgNone, lxdDefaultProject),
	}, {
		name:     "standalone-no-nic",
		argv:     []string{lxdSetupSubcommandName},
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: {"root": rootDisk}},
		wantMsg:  fmt.Sprintf(msgNone, lxdDefaultProject),
	}, {
		name: "standalone-several-bridges",
		argv: []string{lxdSetupSubcommandName},
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: {
			"root": rootDisk, "eth0": {"type": "nic", "network": "lxdbr0"}, "eth1": {"type": "nic", "network": "lxdbr1"},
		}},
		wantMsg: fmt.Sprintf(msgSeveral, lxdDefaultProject),
	}, {
		name:     "standalone-no-address",
		argv:     []string{lxdSetupSubcommandName},
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: eth0On("noaddr")},
		networks: map[string]fakeLxdNetwork{"noaddr": {typ: "bridge", managed: true, config: map[string]string{lxdKeyIPv4: "none", lxdKeyIPv6: "none"}}},
		wantMsg:  msgNoAddr,
	}, {
		name:     "standalone-address-not-an-address",
		argv:     []string{lxdSetupSubcommandName},
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: eth0On("odd")},
		networks: map[string]fakeLxdNetwork{"odd": {typ: "bridge", managed: true, config: map[string]string{lxdKeyIPv4: `10.0.0.1"'$(id)/24`}}},
		wantMsg:  msgNoAddr,
	}, {
		name:    "snapcraft-own-profile",
		argv:    []string{snapcraftSetupSubcommandName},
		project: snapProject,
		profiles: map[string]map[string]map[string]string{
			lxdDefaultProject: eth0On("lxdbr0"),
			snapProject:       eth0On("lxdbr1"),
		},
		want: "10.99.0.1",
	}, {
		name:     "snapcraft-project-missing",
		argv:     []string{snapcraftSetupSubcommandName},
		project:  snapProject,
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: eth0On("lxdbr0")},
		want:     v4,
	}, {
		name:     "snapcraft-project-missing-no-bridge",
		argv:     []string{snapcraftSetupSubcommandName},
		project:  snapProject,
		profiles: map[string]map[string]map[string]string{lxdDefaultProject: {"root": rootDisk}},
		wantMsg:  fmt.Sprintf(msgNone, lxdDefaultProject),
	}, {
		name:     "snapcraft-docker0-only",
		argv:     []string{snapcraftSetupSubcommandName},
		project:  snapProject,
		profiles: map[string]map[string]map[string]string{snapProject: {"root": rootDisk, "eth0": {"type": "nic", "nictype": "bridged", "parent": "docker0"}}},
		wantMsg:  fmt.Sprintf(msgNone, snapProject),
	}, {
		name:     "project-ipv6-only",
		argv:     []string{lxdSetupSubcommandName, "-project", "foo"},
		project:  "foo",
		profiles: map[string]map[string]map[string]string{"foo": eth0On("v6br")},
		want:     "[fd42::1]",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			noDaemon(t)

			networks := fakeNetworks
			if tc.networks != nil {
				networks = tc.networks
			}

			inv := invoke(t, append([]string{ctlName, setupSubcommandName}, append(tc.argv, "-addr", testAddr)...)...)
			check(t, inv.ExpectExitCode(0), inv.ExpectStderr(""))

			script := withoutSocketGuard(inv.Stdout.String()) // there is no LXD socket

			for _, shell := range testShells(t) {
				t.Run(filepath.Base(shell), func(t *testing.T) {
					dir := writeFakeLxc(t, fakeLxdWorld{profiles: tc.profiles, networks: networks})
					out, err := runScriptIn(shell, script, dir)

					if tc.want == "" {
						expectShellFailure(t, out, err, "pkgproxyctl setup: "+tc.wantMsg)

						for _, f := range []string{"post.json", "profile.yaml", "patch.json"} {
							if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
								t.Errorf("the script went on to write %s", f)
							}
						}

						return
					}

					if err != nil {
						t.Fatalf("script failed: %v; output:\n%s", err, out)
					}

					if len(out) != 0 {
						t.Errorf("script printed:\n%s", out)
					}

					checkFakeLxdWrites(t, dir, tc.project, tc.want)
				})
			}
		})
	}
}

// checkFakeLxdWrites checks that host reached the admin POST and the
// profile writeFakeLxc's lxc received: the PATCH of project's default
// profile, or the standalone profile when project is "".
func checkFakeLxdWrites(t *testing.T, dir, project, host string) {
	t.Helper()

	read := func(name string) string {
		t.Helper()

		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("the script did not write %s: %v", name, err)
		}

		return string(b)
	}

	var post lxdProvisionBody
	if err := json.Unmarshal([]byte(read("post.json")), &post); err != nil {
		t.Fatalf("admin POST body: %v", err)
	}

	if post != (lxdProvisionBody{Host: host, Port: ":3142"}) {
		t.Errorf("admin POST = %+v, want host %q, port :3142", post, host)
	}

	goProxy := "http://" + host + ":3142/go,direct"
	snapAPI := "http://" + host + ":3142"

	if project == "" {
		yaml := read("profile.yaml")
		if !strings.Contains(yaml, "    environment.GOPROXY: "+goProxy+"\n") {
			t.Errorf("profile does not set GOPROXY to %s:\n%s", goProxy, yaml)
		}

		if !strings.Contains(yaml, "    environment.SNAPPY_FORCE_API_URL: "+snapAPI+"\n") {
			t.Errorf("profile does not set SNAPPY_FORCE_API_URL to %s:\n%s", snapAPI, yaml)
		}

		return
	}

	var patch struct {
		Config map[string]string `json:"config"`
	}

	if err := json.Unmarshal([]byte(read("patch.json")), &patch); err != nil {
		t.Fatalf("PATCH body: %v", err)
	}

	if got := patch.Config[configKeyGoProxy]; got != goProxy {
		t.Errorf("PATCH sets GOPROXY to %q, want %q", got, goProxy)
	}

	// For "snap download", which craft-parts runs for stage-snaps and
	// which asks the store itself, not through snapd.
	if got := patch.Config[configKeySnapAPI]; got != snapAPI {
		t.Errorf("PATCH sets SNAPPY_FORCE_API_URL to %q, want %q", got, snapAPI)
	}

	if log := read("lxc.log"); !strings.Contains(log, " local:/1.0/profiles/default?project="+project+"\n") {
		t.Errorf("the PATCH did not go to project %s; lxc calls:\n%s", project, log)
	}
}

// lxdProvisionBody is the admin POST body the scripts send.
type lxdProvisionBody struct {
	Host string `json:"host"`
	Port string `json:"port"`
}

// TestCtlSetupLxd_NeverConnectsToLXD checks that pkgproxyctl never opens
// LXD's socket, apply or undo: under the snap's confinement that is
// denied, and logged as an AppArmor denial on every run, so the script
// asks LXD through lxc instead (gitlab.com/zygoon/pkgproxy#64). A probe
// connection made afterwards must be the first the socket accepts.
func TestCtlSetupLxd_NeverConnectsToLXD(t *testing.T) {
	noDaemon(t)

	sock := filepath.Join(t.TempDir(), "lxd.sock")

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("cannot listen on a UNIX socket here: %v", err)
	}

	t.Cleanup(func() { _ = ln.Close() })

	saved := lxdSocketPaths
	lxdSocketPaths = []string{sock}

	t.Cleanup(func() { lxdSocketPaths = saved })

	for _, argv := range [][]string{
		{lxdSetupSubcommandName},
		{lxdSetupSubcommandName, "-project", "foo"},
		{lxdSetupSubcommandName, "-undo"},
		{snapcraftSetupSubcommandName},
		{snapcraftSetupSubcommandName, "-undo"},
	} {
		inv := invoke(t, append([]string{ctlName, setupSubcommandName}, argv...)...)
		check(t, inv.ExpectExitCode(0), inv.ExpectStdoutFragment(cmdtest.CannedOutput("[ -w "+shellQuote(sock)+" ]")))
	}

	probe, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := probe.Write([]byte("probe")); err != nil {
		t.Fatal(err)
	}

	_ = probe.Close()

	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = conn.Close() }()

	if got, _ := io.ReadAll(conn); string(got) != "probe" {
		t.Errorf("pkgproxyctl connected to LXD's socket and sent %q", got)
	}
}

// TestPrintLxdInstructions_PipedToShRunsToTheEnd runs the piped apply
// script of "setup lxd" as "pkgproxyctl setup lxd | sh" does, with the
// script on sh's stdin: "lxc profile create", which reads a profile from
// a stdin that is not a terminal, must not take the rest of the script,
// and the profile must still be written.
func TestPrintLxdInstructions_PipedToShRunsToTheEnd(t *testing.T) {
	var buf bytes.Buffer

	printLxdInstructions(context.Background(), &buf, ":3142", "", false)

	for _, shell := range testShells(t) {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			dir := writeFakeLxc(t, fakeLxdWorld{profiles: map[string]map[string]map[string]string{lxdDefaultProject: eth0On("lxdbr0")}, networks: fakeNetworks})

			cmd := exec.Command(shell)
			cmd.Stdin = strings.NewReader(withoutSocketGuard(buf.String()))

			cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))

			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("script failed: %v; output:\n%s", err, out)
			}

			if data, _ := os.ReadFile(filepath.Join(dir, "created.yaml")); len(data) != 0 {
				t.Errorf("lxc profile create read the rest of the script:\n%s", data)
			}

			if data, err := os.ReadFile(filepath.Join(dir, "profile.yaml")); err != nil || !strings.Contains(string(data), "environment.GOPROXY") {
				t.Errorf("the profile was not written (%v):\n%s", err, data)
			}
		})
	}
}
