// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCtlSetupApt_Help(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName, aptSetupSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl setup apt [OPTIONS]

Print how to make apt download through pkgproxy.

On a terminal it explains each step. Otherwise it prints only the
commands, ready to be piped to sh.

Available options:
  -addr string
    <TAB>pkgproxy's -addr; taken from the running pkgproxy when not given (default ":3142")
  -undo
    <TAB>print commands to undo this setup instead of applying it
`))
}

func TestCtlSetupApt(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, aptSetupSubcommandName, "-addr", testAddr)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
{
mkdir -p /etc/apt/apt.conf.d
echo 'Acquire::http::Proxy "http://192.0.2.1:3142";' > /etc/apt/apt.conf.d/99pkgproxy
if dpkg --compare-versions "$(dpkg-query -W -f='${Version}' apt)" lt 3.1.3; then echo 'Acquire::Retries::Delay "false";' >> /etc/apt/apt.conf.d/99pkgproxy; fi
}
`),
		inv.ExpectStderr(""))
}

func TestCtlSetupApt_Undo(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, aptSetupSubcommandName, "-undo")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("{\nrm -f /etc/apt/apt.conf.d/99pkgproxy\n}\n"),
		inv.ExpectStderr(""))
}

func TestAptScript_IsValidShell(t *testing.T) {
	shSyntaxCheck(t, strings.Join(aptScript("http://192.0.2.1:3142", false), "\n")+"\n")
	shSyntaxCheck(t, strings.Join(aptScript("http://192.0.2.1:3142", true), "\n")+"\n")
}

// TestAptScript_NoRetryDelayOnlyBeforeTheFix runs the script against a
// temporary apt.conf.d, with a dpkg-query that reports the given apt version
// and the real dpkg comparing it: an apt older than 3.1.3 hangs on a
// delayed retry (LP #2003851) and gets Acquire::Retries::Delay "false"; a
// newer one does not.
func TestAptScript_NoRetryDelayOnlyBeforeTheFix(t *testing.T) {
	dpkg, err := exec.LookPath("dpkg")
	if err != nil {
		t.Skip("dpkg not installed")
	}

	const proxyLine = `Acquire::http::Proxy "http://192.0.2.1:3142";` + "\n"

	for _, tc := range []struct{ version, want string }{
		{"2.8.3", proxyLine + `Acquire::Retries::Delay "false";` + "\n"},
		{"3.0.3", proxyLine + `Acquire::Retries::Delay "false";` + "\n"},
		{"3.1.3", proxyLine},
		{"3.1.4ubuntu1", proxyLine},
		{"3.3.3", proxyLine},
	} {
		t.Run(tc.version, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			confDir := filepath.Join(dir, "apt.conf.d")

			if err := os.Mkdir(bin, 0o755); err != nil {
				t.Fatal(err)
			}

			fake := "#!/bin/sh\nprintf '%s' " + shellQuote(tc.version) + "\n"
			if err := os.WriteFile(filepath.Join(bin, "dpkg-query"), []byte(fake), 0o755); err != nil {
				t.Fatal(err)
			}

			if err := os.Symlink(dpkg, filepath.Join(bin, "dpkg")); err != nil {
				t.Fatal(err)
			}

			script := strings.ReplaceAll(strings.Join(aptScript("http://192.0.2.1:3142", false), "\n"), "/etc/apt/apt.conf.d", confDir)

			env := append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			cmd := exec.Command("sh", "-ec", script)
			cmd.Env = env

			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("script failed: %v\n%s\nscript:\n%s", err, out, script)
			}

			got, err := os.ReadFile(filepath.Join(confDir, "99pkgproxy"))
			if err != nil {
				t.Fatal(err)
			}

			if string(got) != tc.want {
				t.Errorf("apt %s: wrote %q, want %q", tc.version, got, tc.want)
			}
		})
	}
}
