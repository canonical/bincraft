// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
)

// testAddr is the -addr the setup command tests pass, so that their output
// does not depend on the test machine's hostname.
const testAddr = "192.0.2.1:3142"

const setupUsage = `<IGNORE>
Usage: pkgproxyctl setup COMMAND [...]

Available commands:
  apt         print how to make apt download through pkgproxy
  snap        print how to make snapd download snaps through pkgproxy
  go          print how to make the go command fetch modules through pkgproxy
  docker      print how to make Docker pull Docker Hub images through pkgproxy
  lxd         print how to make LXD containers download through pkgproxy
  lxd-remote  print how to add pkgproxy as a caching LXD image server
  snapcraft   print how to make snapcraft's LXD builds download through pkgproxy
  rockcraft   print how to make rockcraft's LXD builds download through pkgproxy
  charmcraft  print how to make charmcraft's LXD builds download through pkgproxy
`

func TestCtlSetup_Help(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(setupUsage))
}

func TestCtlSetup_NoCommand(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(scriptFailed+"\n"),
		inv.ExpectStderr(setupUsage+"pkgproxyctl error: expected command name\n"))
}

// TestCtlSetup_DefaultAddrUsesHostname covers setup run with no -addr and
// no daemon to ask: the default -addr listens on every interface, so the
// printed URL names this machine.
func TestCtlSetup_DefaultAddrUsesHostname(t *testing.T) {
	noDaemon(t)

	hostname, err := os.Hostname()
	if err != nil {
		t.Skip(err)
	}

	inv := invoke(t, ctlName, setupSubcommandName, goSetupSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdoutTemplate("{\ngo env -w GOPROXY=http://<VARIABLE host>:3142/go,direct\n}\n",
			map[string]string{"host": hostname}),
		inv.ExpectStderr(""))
}

// TestCtlSetup_AddrFromDaemon covers setup asking the running daemon for
// its -addr, and an explicit -addr overriding the daemon's.
func TestCtlSetup_AddrFromDaemon(t *testing.T) {
	sockPath := unixServer(t, &statsapi.Handler{Info: statsapi.Info{Addr: "192.0.2.7:8080", LXDTLSAddr: "off"}})
	t.Setenv(snapCommonEnvVar, filepath.Dir(sockPath))

	inv := invoke(t, ctlName, setupSubcommandName, goSetupSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("{\ngo env -w GOPROXY=http://192.0.2.7:8080/go,direct\n}\n"),
		inv.ExpectStderr(""))

	inv = invoke(t, ctlName, setupSubcommandName, goSetupSubcommandName, "-addr", testAddr)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("{\ngo env -w GOPROXY=http://192.0.2.1:3142/go,direct\n}\n"),
		inv.ExpectStderr(""))
}

func TestCtlSetup_BadFlag(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName, aptSetupSubcommandName, "-bogus")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(scriptFailed+"\n"),
		inv.ExpectStderrFragment("flag provided but not defined: -bogus\n"),
		inv.ExpectStderrFragment("Usage: pkgproxyctl setup apt [OPTIONS]\n"))
}

func TestCtlSetup_RejectsArguments(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, aptSetupSubcommandName, "-addr", testAddr, "now", "please")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(scriptFailed+"\n"),
		inv.ExpectStderrFragment("Usage: pkgproxyctl setup apt [OPTIONS]\n"),
		inv.ExpectStderrFragment("\npkgproxyctl error: cannot run pkgproxyctl setup apt: unexpected arguments: \"now\" \"please\"\n"))
}

// TestCtlSetup_AFailurePipedToShFails runs what a failing setup prints,
// as "pkgproxyctl setup apt now | sh" does: sh must fail too, not run an
// empty script and succeed.
func TestCtlSetup_AFailurePipedToShFails(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, aptSetupSubcommandName, "-addr", testAddr, "now")
	check(t, inv.ExpectExitCode(1))

	for _, shell := range testShells(t) {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			if out, err := runScriptIn(shell, inv.Stdout.String(), t.TempDir()); err == nil {
				t.Errorf("sh ran the failing setup's output and succeeded:\n%s", out)
			}
		})
	}
}
