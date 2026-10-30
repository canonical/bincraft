// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import "testing"

func TestCtlSetupSnap_Help(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName, snapSetupSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl setup snap [OPTIONS]

Print how to make snapd download snaps through pkgproxy.

On a terminal it explains each step. Otherwise it prints only the
commands, ready to be piped to sh.

Available options:
  -addr string
    <TAB>pkgproxy's -addr; taken from the running pkgproxy when not given (default ":3142")
  -undo
    <TAB>print commands to undo this setup instead of applying it
`))
}

func TestCtlSetupSnap(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, snapSetupSubcommandName, "-addr", testAddr)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
{
mkdir -p /etc/systemd/system/snapd.service.d
echo '[Service]' > /etc/systemd/system/snapd.service.d/pkgproxy.conf
echo 'Environment=SNAPPY_FORCE_API_URL=http://192.0.2.1:3142' >> /etc/systemd/system/snapd.service.d/pkgproxy.conf
systemctl daemon-reload
systemctl restart snapd
}
`),
		inv.ExpectStderr(""))
}

func TestCtlSetupSnap_Undo(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, snapSetupSubcommandName, "-undo")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(`<IGNORE>
{
rm -f /etc/systemd/system/snapd.service.d/pkgproxy.conf
systemctl daemon-reload
systemctl restart snapd
}
`),
		inv.ExpectStderr(""))
}
