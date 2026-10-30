// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// The piped "setup lxd" and "setup snapcraft" scripts point containers
// at the bridge they reach the host on, and ask LXD for it at run time,
// through lxc (gitlab.com/zygoon/pkgproxy#64). pkgproxyctl itself never
// talks to LXD's socket: under the snap's strict confinement it has no
// access to it, and the lxd interface that would grant it needs a store
// grant and gives root-equivalent access. The script runs as the user,
// unconfined, in the lxd group, so lxc works there. See
// docs/design/build-containers.md §16.9.

// lxdHostVar is the shell variable the scripts set to the bridge
// address, in the form a URL needs (an IPv6 address in brackets), and
// lxdHostRef is how they refer to it.
const (
	lxdHostVar = "host"
	lxdHostRef = "${" + lxdHostVar + "}"
)

// lxdHostSentinel stands for the bridge address in the JSON and YAML
// pkgproxyctl renders, until spliceHostSingleQuoted or
// spliceHostHeredoc turns it into a reference to lxdHostVar. It has no
// character that JSON, YAML or sh treat specially.
const lxdHostSentinel = "@PKGPROXY_LXD_HOST@"

// lxdDefaultProject is the project LXD uses when none is named: the
// standalone pkgproxy profile and lxc launch without --project live there.
const lxdDefaultProject = "default"

// spliceHostSingleQuoted replaces lxdHostSentinel in s, which is to be
// put inside single quotes, with a reference to lxdHostVar: it closes the
// quotes, expands the variable in double quotes and opens them again.
// The scripts only set lxdHostVar to digits, hex letters, dots, colons
// and brackets (lxdBridgeDetectScript), so the value needs no escaping in
// JSON either.
func spliceHostSingleQuoted(s string) string {
	return strings.ReplaceAll(s, lxdHostSentinel, `'"`+lxdHostRef+`"'`)
}

// heredocEscaper escapes what an unquoted here-document expands.
var heredocEscaper = strings.NewReplacer(`\`, `\\`, "$", `\$`, "`", "\\`")

// spliceHostHeredoc returns s for an unquoted here-document (<<EOF), in
// which only lxdHostSentinel, replaced with lxdHostRef, is expanded.
func spliceHostHeredoc(s string) string {
	return strings.ReplaceAll(heredocEscaper.Replace(s), lxdHostSentinel, lxdHostRef)
}

// msgLxdNoBridge stops the script when no nic of the default profile is
// on a bridge LXD manages.
const msgLxdNoBridge = "cannot find the bridge LXD containers use: no nic of the default profile of project %q is on a bridge LXD manages. Run \"lxd init\" to create one, or add a nic on one to that profile"

// msgLxdSeveralBridges stops the script when the nics of the default
// profile are on different bridges LXD manages.
const msgLxdSeveralBridges = "cannot choose the bridge LXD containers use: the nics of the default profile of project %q are on different bridges LXD manages. Put them on one"

// msgLxdNoBridgeAddress stops the script when LXD gives the bridge no
// address it can use.
const msgLxdNoBridgeAddress = "cannot use the address of the bridge LXD containers use: give it an ipv4.address or ipv6.address with \"lxc network set\""

// lxdBridgeDetectScript returns the lines of the piped apply script that
// set lxdHostVar to the address of the bridge containers in project
// reach the host on, or stop the script. The bridge is the one LXD
// manages (an unmanaged one, such as Docker's docker0, is never taken)
// that the nics of project's default profile are on: a nic's network,
// or its parent for nictype bridged. A project that does not exist yet,
// such as snapcraft's before its first build, falls back to the default
// project, whose default profile craft-providers copies. The address is
// the bridge's ipv4.address, else its ipv6.address, without the prefix
// length. It is POSIX sh, for dash too, and needs nothing but lxc, grep
// and sort.
func lxdBridgeDetectScript(ctx context.Context, project string) string {
	if project == "" {
		project = lxdDefaultProject
	}

	// fail stops the script with msg(p), the message naming project p:
	// the default project when the script fell back to it.
	fail := func(msg func(p string) string) string {
		if project == lxdDefaultProject {
			return shellFail(msg(project))
		}

		return fmt.Sprintf(`if [ "$project" = %s ]; then %s; else %s; fi`, lxdDefaultProject, shellFail(msg(lxdDefaultProject)), shellFail(msg(project)))
	}

	noBridge := func(p string) string {
		return "pkgproxyctl setup: " + fmt.Sprintf(l10n.D.Tr(ctx, msgLxdNoBridge), p)
	}

	severalBridges := func(p string) string {
		return "pkgproxyctl setup: " + fmt.Sprintf(l10n.D.Tr(ctx, msgLxdSeveralBridges), p)
	}

	get := func(key string) string {
		return fmt.Sprintf(`lxc profile device get %s "$dev" %s --project "$project"`, lxdLocalDefaultProfile, key)
	}

	var b strings.Builder

	b.WriteString("project=" + shellQuote(project) + "\n")

	if project != lxdDefaultProject {
		fmt.Fprintf(&b, "lxc project show %s\"$project\" >/dev/null 2>&1 || project=%s\n", lxdLocalRemote, lxdDefaultProject)
	}

	fmt.Fprintf(&b, "bridges=$(lxc profile device list %s --project \"$project\" | while IFS= read -r dev; do\n", lxdLocalDefaultProfile)
	fmt.Fprintf(&b, "  [ \"$(%s)\" = nic ] || continue\n", get(lxdDeviceKeyType))
	fmt.Fprintf(&b, "  net=$(%s)\n", get(lxdDeviceKeyNetwork))
	fmt.Fprintf(&b, "  [ -n \"$net\" ] || [ \"$(%s)\" != bridged ] || net=$(%s)\n", get(lxdDeviceKeyNicType), get(lxdDeviceKeyParent))
	b.WriteString("  [ -n \"$net\" ] || continue\n")
	fmt.Fprintf(&b, "  show=$(lxc network show %s\"$net\" --project \"$project\" 2>/dev/null) || continue\n", lxdLocalRemote)
	b.WriteString("  printf '%s\\n' \"$show\" | grep -qx 'managed: true' && printf '%s\\n' \"$show\" | grep -qx 'type: bridge' && printf '%s\\n' \"$net\"\n")
	b.WriteString("done | sort -u)\n")
	fmt.Fprintf(&b, "[ -n \"$bridges\" ] || %s\n", fail(noBridge))
	fmt.Fprintf(&b, "case \"$bridges\" in *[[:space:]]*) %s ;; esac\n", fail(severalBridges))

	addrGet := func(key string) string {
		return fmt.Sprintf(`addr=$(lxc network get %s"$bridges" %s --project "$project"); addr=${addr%%%%/*}`, lxdLocalRemote, key)
	}

	b.WriteString(addrGet(lxdKeyIPv4) + "\n")
	fmt.Fprintf(&b, "case \"$addr\" in ''|none) %s; %s=\"[$addr]\" ;; *) %s=$addr ;; esac\n", addrGet(lxdKeyIPv6), lxdHostVar, lxdHostVar)
	fmt.Fprintf(&b, "case \"$addr\" in ''|none|*[!0-9A-Fa-f.:]*) %s ;; esac", shellFail("pkgproxyctl setup: "+l10n.D.Tr(ctx, msgLxdNoBridgeAddress)))

	return b.String()
}

// lxdKeyIPv4 and lxdKeyIPv6 are the LXD network config keys of a
// bridge's address.
const (
	lxdKeyIPv4 = "ipv4.address"
	lxdKeyIPv6 = "ipv6.address"
)

// The LXD profile device keys the script reads.
const (
	lxdDeviceKeyType    = "type"
	lxdDeviceKeyNetwork = "network"
	lxdDeviceKeyNicType = "nictype"
	lxdDeviceKeyParent  = "parent"
)

// lxdBridgeGuide adds to g the steps that find the bridge address on a
// terminal, where the reader runs the commands by hand, rather than
// lxdBridgeDetectScript, which stops with "exit 1" and would close the
// reader's own shell.
func lxdBridgeGuide(ctx context.Context, g *guide, project string) {
	if project == "" {
		project = lxdDefaultProject
	}

	g.para(fmt.Sprintf(l10n.D.Tr(ctx, "Containers reach pkgproxy on the bridge that LXD manages and the default profile of project %q puts them on. Find the network of the profile's nic device (often eth0), check that LXD manages it (\"managed: true\"), and read its address:"), project))
	g.code(
		fmt.Sprintf("lxc profile device get %s eth0 network --project %s", lxdLocalDefaultProfile, project),
		fmt.Sprintf("lxc network show %slxdbr0 --project %s", lxdLocalRemote, project),
	)
	g.para(fmt.Sprintf(l10n.D.Tr(ctx, "Set %s to that address, without the prefix length (ipv4.address, or ipv6.address in brackets when ipv4.address is none), for the commands below; %s stands for it:"), lxdHostVar, lxdHostPlaceholder))
	g.code(lxdHostVar + "=" + lxdHostPlaceholder)
}

// lxdHostPlaceholder stands for the bridge address in the terminal
// guides, where the reader fills it in.
const lxdHostPlaceholder = "ADDRESS"
