// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCtlSetupLxdRemote_Help(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName, lxdRemoteSetupSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl setup lxd-remote [OPTIONS]

Print how to add pkgproxy as a caching LXD image server.

On a terminal it explains each step. Otherwise it prints only the
commands, ready to be piped to sh.

Available options:
  -addr string
    <TAB>pkgproxy's -addr; taken from the running pkgproxy when not given (default ":3142")
  -base-path string
    <TAB>pkgproxy's -lxd-base-path (default "/lxd")
  -lxd-remote value
    <TAB>LXD image server to cache, as name=url; repeatable; name= drops a default; "off" caches none (default: craft-com.ubuntu.cloud-buildd, craft-com.ubuntu.cloud-buildd-daily, pkgproxy-images, pkgproxy-ubuntu, pkgproxy-ubuntu-daily)
  -lxd-tls-addr string
    <TAB>pkgproxy's -lxd-tls-addr; taken from the running pkgproxy when not given (default ":3143")
  -undo
    <TAB>print commands to undo this setup instead of applying it
`))
}

// lxdRemoteOnlyUbuntu removes every default remote but pkgproxy-ubuntu,
// keeping the expected output short.
var lxdRemoteOnlyUbuntu = []string{
	"-lxd-remote", "craft-com.ubuntu.cloud-buildd=",
	"-lxd-remote", "craft-com.ubuntu.cloud-buildd-daily=",
	"-lxd-remote", "pkgproxy-images=",
	"-lxd-remote", "pkgproxy-ubuntu-daily=",
}

func TestCtlSetupLxdRemote(t *testing.T) {
	noDaemon(t)

	args := append([]string{ctlName, setupSubcommandName, lxdRemoteSetupSubcommandName, "-addr", testAddr, "-lxd-tls-addr", ":8443"}, lxdRemoteOnlyUbuntu...)
	inv := invoke(t, args...)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
{
[ "$(id -u)" = 0 ] && [ -n "${SUDO_USER:-}" ] && { echo 'pkgproxyctl setup lxd-remote: run this as the user who runs lxc, not with sudo: it changes that user'\''s own lxc configuration' >&2; exit 1; }
lxc list >/dev/null 2>&1 || true
LXC_CONF_DIR="$HOME/.config/lxc"; [ -f "$HOME/snap/lxd/common/config/config.yml" ] && LXC_CONF_DIR="$HOME/snap/lxd/common/config"
mkdir -p "$LXC_CONF_DIR/servercerts"
EXISTING=$(lxc remote list --format csv 2>/dev/null | awk -F, -v n='pkgproxy-ubuntu' '$1==n{print $2; exit}')
[ -n "$EXISTING" ] && [ "$EXISTING" != 'https://192.0.2.1:8443/lxd/pkgproxy-ubuntu' ] && lxc remote remove pkgproxy-ubuntu && EXISTING=""
[ -z "$EXISTING" ] && lxc remote add pkgproxy-ubuntu 'https://192.0.2.1:8443/lxd/pkgproxy-ubuntu' --protocol=simplestreams
curl -fsS http://192.0.2.1:3142/pkgproxy-lxd-cert.pem -o "$LXC_CONF_DIR/servercerts/pkgproxy-ubuntu.crt"
}
`),
		inv.ExpectStderr(""))
}

func TestCtlSetupLxdRemote_Undo(t *testing.T) {
	noDaemon(t)

	args := append([]string{ctlName, setupSubcommandName, lxdRemoteSetupSubcommandName, "-addr", testAddr, "-undo"}, lxdRemoteOnlyUbuntu...)
	inv := invoke(t, args...)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
{
[ "$(id -u)" = 0 ] && [ -n "${SUDO_USER:-}" ] && { echo 'pkgproxyctl setup lxd-remote: run this as the user who runs lxc, not with sudo: it changes that user'\''s own lxc configuration' >&2; exit 1; }
lxc list >/dev/null 2>&1 || true
LXC_CONF_DIR="$HOME/.config/lxc"; [ -f "$HOME/snap/lxd/common/config/config.yml" ] && LXC_CONF_DIR="$HOME/snap/lxd/common/config"
EXISTING=$(lxc remote list --format csv 2>/dev/null | awk -F, -v n='pkgproxy-ubuntu' '$1==n{print $2; exit}')
case "$EXISTING" in https://*'/lxd/pkgproxy-ubuntu') lxc remote remove pkgproxy-ubuntu && rm -f "$LXC_CONF_DIR/servercerts/pkgproxy-ubuntu.crt" ;; esac
}
`),
		inv.ExpectStderr(""))
}

func TestCtlSetupLxdRemote_BadRemote(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName, lxdRemoteSetupSubcommandName, "-lxd-remote", "bogus")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(scriptFailed+"\n"),
		inv.ExpectStderrFragment(`pkgproxyctl error: invalid value "bogus" for flag -lxd-remote: expected "off" or name=url`))
}

// TestCtlSetupLxdRemote_UndoRuns runs the piped scripts of setup
// lxd-remote under the test shells with the fake lxc of writeFakeLxc, on a
// machine where snapcraft already added its craft-com remote, pointing at
// the real upstream, and the user has a remote of their own under one of
// pkgproxy's names. Undo before setup changes nothing, the user's remote
// included, where it used to add every remote; setup then undo leaves
// only the craft-com remotes, on their real upstream, and removes every
// certificate setup pinned; undo again changes nothing.
func TestCtlSetupLxdRemote_UndoRuns(t *testing.T) {
	noDaemon(t)

	script := func(argv ...string) string {
		t.Helper()

		inv := invoke(t, append([]string{ctlName, setupSubcommandName, lxdRemoteSetupSubcommandName, "-addr", testAddr, "-lxd-tls-addr", ":8443", "-lxd-remote", "pkgproxy-images="}, argv...)...)
		check(t, inv.ExpectExitCode(0), inv.ExpectStderr(""))

		return inv.Stdout.String()
	}

	apply, undo := script(), script("-undo")

	const (
		buildd     = "craft-com.ubuntu.cloud-buildd"
		builddURL  = "https://cloud-images.ubuntu.com/buildd/releases"
		mine       = "pkgproxy-ubuntu-daily"
		mineURL    = "https://images.example.org/daily"
		dailyName  = "craft-com.ubuntu.cloud-buildd-daily"
		dailyURL   = "https://cloud-images.ubuntu.com/buildd/daily"
		ubuntuName = "pkgproxy-ubuntu"
	)

	before := map[string]string{buildd: builddURL, mine: mineURL}

	for _, shell := range testShells(t) {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			dir := writeFakeLxc(t, fakeLxdWorld{remotes: before})
			home := t.TempDir()
			certs := filepath.Join(home, ".config", "lxc", "servercerts")

			run := func(what, script string) {
				t.Helper()

				cmd := exec.Command(shell, "-c", script)

				cmd.Env = append(os.Environ(), "HOME="+home, "SUDO_USER=", "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))

				if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
					t.Fatalf("%s failed (%v) or printed:\n%s", what, err, out)
				}
			}

			remotes := func() map[string]string {
				t.Helper()

				data, _ := os.ReadFile(filepath.Join(dir, "remotes.csv"))
				got := map[string]string{}

				for line := range strings.Lines(string(data)) {
					fields := strings.Split(line, ",")
					got[fields[0]] = fields[1]
				}

				return got
			}

			expect := func(what string, want map[string]string) {
				t.Helper()

				if got := remotes(); !reflect.DeepEqual(got, want) {
					t.Errorf("remotes after %s = %v, want %v", what, got, want)
				}
			}

			certNames := func() []string {
				t.Helper()

				entries, _ := os.ReadDir(certs)
				names := make([]string, 0, len(entries))

				for _, e := range entries {
					names = append(names, e.Name())
				}

				return names
			}

			run("undo before setup", undo)
			expect("undo before setup", before)

			run("setup", apply)

			pkgproxy := func(name string) string { return "https://192.0.2.1:8443/lxd/" + name }

			expect("setup", map[string]string{buildd: pkgproxy(buildd), dailyName: pkgproxy(dailyName), ubuntuName: pkgproxy(ubuntuName), mine: pkgproxy(mine)})

			if got := certNames(); len(got) != 4 {
				t.Errorf("setup pinned %v, want 4 certificates", got)
			}

			after := map[string]string{buildd: builddURL, dailyName: dailyURL}

			run("undo", undo)
			expect("undo", after)

			if got := certNames(); len(got) != 0 {
				t.Errorf("undo left certificates %v", got)
			}

			run("undo again", undo)
			expect("undo again", after)
		})
	}
}
