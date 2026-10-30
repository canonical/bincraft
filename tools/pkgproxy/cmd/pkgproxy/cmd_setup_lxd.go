// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"

	"gitlab.com/zygoon/pkgproxy/internal/adminapi"
	"gitlab.com/zygoon/pkgproxy/internal/gomod"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/lxdprovision"
)

// ctlSetupLxdCmd implements "pkgproxyctl setup lxd": print copy-paste-ready
// commands that configure an LXD profile to route apt, snap store API, and
// go module traffic through pkgproxy for containers launched by
// craft-providers/snapcraft. When stdout is a TTY, prints guidance; when
// piped (e.g. `... | sh`), prints only the executable commands — the same
// apt/snap/go/setup shape, with no separate --apply path (removed:
// gitlab.com/zygoon/pkgproxy#16 — piping already covered every case
// --apply did, once the -project case's profile PATCH, and the standalone
// case's create-if-missing check, were reproduced as printed commands).
type ctlSetupLxdCmd struct {
	addr    string
	project string
	undo    bool
}

func (cmd *ctlSetupLxdCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "print how to make LXD containers download through pkgproxy")
}

func (cmd *ctlSetupLxdCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	addAddrFlag(ctx, fl, &cmd.addr)
	fl.StringVar(&cmd.project, "project", "", l10n.D.Tr(ctx, "LXD project whose default profile to change, such as \"snapcraft\"; without it a separate \"pkgproxy\" profile is made, to add to containers yourself"))
	addUndoFlag(ctx, fl, &cmd.undo)

	return fl
}

func (cmd *ctlSetupLxdCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printSetupUsage(ctx, fl, l10n.D.Tr(ctx, "Print how to make LXD containers download apt packages, snaps and Go modules through pkgproxy."))
}

func (cmd *ctlSetupLxdCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	applyDaemonInfo(ctx, fl, &cmd.addr, nil)

	_, stdout, _ := cmdr.Stdio(ctx)

	// The bridge address is not pkgproxyctl's to find: the script asks
	// LXD for it (lxdBridgeDetectScript).
	printLxdInstructions(ctx, stdout, addrPort(cmd.addr), cmd.project, cmd.undo)

	return nil
}

func (cmd *ctlSetupLxdCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// lxdAptDeviceName and lxdSnapdDeviceName are the profile disk device
// names "setup lxd"/"setup snapcraft" add. Named specifically (not
// discovered by prefix/pattern) so undo
// (renderProjectUndoRemoveDeviceCommand) can remove exactly these two
// devices and never touch an unrelated device a real operator may have
// added to the same profile.
const (
	lxdAptDeviceName   = "pkgproxy-apt-conf"
	lxdSnapdDeviceName = "pkgproxy-snapd-conf"
)

// lxdRawLxcConfig returns the profile's raw.lxc config value: a single
// lxc.hook.pre-start line naming lxdprovision.HTTPSRewriteHookPath().
// Kept as its own small function (rather than inlined at each of the
// three call sites) since the exact "lxc.hook.pre-start = <path>" syntax
// only needs to be right in one place.
func lxdRawLxcConfig() string {
	return "lxc.hook.pre-start = " + lxdprovision.HTTPSRewriteHookPath()
}

// renderProvisionCommand returns the curl command that asks pkgproxy's
// own admin API (internal/adminapi's POST /pkgproxy/v1/lxd-provision) to write
// the apt/snapd config and https-rewrite hook script
// (internal/lxdprovision) that the profile's disk devices/raw.lxc hook
// point at, given the port pkgproxy listens on. The host is the bridge
// address the script itself found (lxdBridgeDetectScript), in lxdHostVar.
//
// This used to be four plain shell commands (mkdir/echo/printf/cat)
// writing those files directly — which needed root, since
// lxdprovision.Dir() lives under a root-owned directory. Delegating the
// actual write to the already-privileged daemon over its local-only
// admin socket removes that requirement entirely: the admin socket is
// open to every local user (see listenAt), so every command "setup
// lxd"/"setup snapcraft" prints, this one included, needs only
// lxd-group membership, for LXD's own socket, never sudo. See
// docs/design/build-containers.md §16.9.
//
// -sS (not -s alone) makes curl report a failure: a bare -sf exits 7
// with no output at all when pkgproxy is not running, which used to
// leave the piped script carrying on silently (gitlab.com/zygoon/
// pkgproxy#62). -o /dev/null keeps the API's reply ("{}") out of the
// script's output; -S still shows an error.
func renderProvisionCommand(port string) string {
	body := fmt.Sprintf(`{"host": %s, "port": %s}`, mustQuoteJSON(lxdHostSentinel), mustQuoteJSON(port))

	return spliceHostSingleQuoted(fmt.Sprintf("curl -sSf -o /dev/null --unix-socket %s -X POST http://localhost%s -d '%s'",
		defaultAdminSocketPath(), adminapi.LXDProvisionPath, body))
}

// lxdDevicesJSON returns the complete JSON object value for the
// "devices" key renderProjectPatchCommand PATCHes onto a project's
// default profile: the two disk devices bind-mounting
// lxdprovision.AptConfPath()/lxdprovision.SnapdConfPath() into the
// container at aptConfPath/snapdConfPath. mustQuoteJSON escapes each
// string value, matching every other JSON string this file assembles by
// hand (see renderProjectPatchCommand).
func lxdDevicesJSON() string {
	return fmt.Sprintf(`{%s: {"type": "disk", "source": %s, "path": %s}, %s: {"type": "disk", "source": %s, "path": %s}}`,
		mustQuoteJSON(lxdAptDeviceName), mustQuoteJSON(lxdprovision.AptConfPath()), mustQuoteJSON(aptConfPath),
		mustQuoteJSON(lxdSnapdDeviceName), mustQuoteJSON(lxdprovision.SnapdConfPath()), mustQuoteJSON(snapdConfPath))
}

// printLxdInstructions writes LXD profile configuration to w, or (when undo
// is true) the commands that remove it — in which case port is unused,
// since none of the undo commands are host-dependent. When isPipe
// returns true (stdout is not a TTY), only executable commands are printed so
// the output can be piped to `sh` for automated setup. Otherwise, prints
// human-friendly guidance and (for apply) the full YAML profile content. If
// project is non-empty, instructions target that LXD project's default
// profile instead of creating a standalone 'pkgproxy' profile.
func printLxdInstructions(ctx context.Context, w io.Writer, port, project string, undo bool) {
	if undo {
		printLxdUndoInstructions(ctx, w, project)

		return
	}

	provisionCmd := renderProvisionCommand(port)

	if !isTerminalWriter(w) {
		// Check LXD's socket first, then ask LXD for the bridge, then
		// stop when provisioning fails: the profile below points at the
		// files it writes, and a container whose disk device source is
		// missing fails to start. All only in the piped script: in a
		// terminal, "exit 1" would close the reader's own shell.
		_, _ = fmt.Fprintln(w, scriptBegin)
		_, _ = fmt.Fprintln(w, lxdSocketGuardScript(ctx, lxdSocketPath()))
		_, _ = fmt.Fprintln(w, lxdBridgeDetectScript(ctx, project))
		_, _ = fmt.Fprintln(w, provisionCmd+" || exit 1")

		if project != "" {
			_, _ = fmt.Fprintln(w, lxdProjectEnsureScript(project))
			_, _ = fmt.Fprintf(w, "%s\n%s\n", renderProjectCleanupCommand(project), renderProjectPatchCommand(port, project))
		} else {
			_, _ = fmt.Fprintln(w, lxdProfileEnsureCmd())
			_, _ = fmt.Fprintln(w, lxdProfileEditCmd(port))
		}

		_, _ = fmt.Fprintln(w, scriptEnd)

		return
	}

	_, _ = lxdGuide(ctx, port, project, provisionCmd).WriteTo(w)
}

// lxdProjectCreateCmds returns the commands that create project as
// craft-providers does before its first build in it
// (craft_providers.lxd.project.create_with_default_profile): "lxc project
// create" with no config, so LXD gives it its default features, then the
// default profile of the default project, as "lxc profile show" prints
// it, written to the new project's default profile with "lxc profile
// edit". LXD gives a new project an empty default profile, with no root
// disk and no nic, and craft-providers copies the default project's for
// its containers to start at all. Creating it here, before the PATCH,
// leaves the project as a later snapcraft build finds it when it made
// the project itself.
func lxdProjectCreateCmds(project string) []string {
	return []string{
		fmt.Sprintf("lxc project create %s%s", lxdLocalRemote, project),
		fmt.Sprintf("lxc profile show %s --project %s | lxc profile edit %s --project %s", lxdLocalDefaultProfile, lxdDefaultProject, lxdLocalDefaultProfile, project),
	}
}

// lxdProjectEnsureScript returns the lines of the piped apply script
// that create project, as lxdProjectCreateCmds does, unless it exists,
// and stop the script when that fails. The profile goes through a
// variable rather than a pipe so that a failing "lxc profile show" stops
// the script instead of writing an empty profile; "lxc profile edit"
// reads it from printf, never the script's own stdin (scriptBegin).
func lxdProjectEnsureScript(project string) string {
	return fmt.Sprintf(`if ! lxc project show %[1]s%[2]s >/dev/null 2>&1; then
  lxc project create %[1]s%[2]s || exit 1
  profile=$(lxc profile show %[3]s --project %[4]s) || exit 1
  printf '%%s\n' "$profile" | lxc profile edit %[3]s --project %[2]s || exit 1
fi`, lxdLocalRemote, project, lxdLocalDefaultProfile, lxdDefaultProject)
}

// lxdProfileEditCmd returns the command that writes the standalone
// pkgproxy profile (renderLxdProfile), with the bridge address from
// lxdHostVar: an unquoted here-document, in which nothing else expands.
func lxdProfileEditCmd(port string) string {
	yaml := strings.TrimSpace(renderLxdProfile(lxdHostSentinel, port))

	return fmt.Sprintf("lxc profile edit %s <<EOF\n%s\nEOF", lxdLocalProfile, spliceHostHeredoc(yaml))
}

// msgLxdImageNotCovered closes both lxd apply guides.
const msgLxdImageNotCovered = "This does not cache the images LXD creates containers from. To cache those too, run \"pkgproxyctl setup lxd-remote\" as the user who runs lxc or snapcraft."

// msgLxdNoRoot tells the reader that no lxd setup step needs root, only
// membership in the lxd group, and how to join it (lxdJoinGroupCmd).
const msgLxdNoRoot = "Run this as yourself: none of it needs root. pkgproxy's admin socket is open to every local user, and LXD's socket to root and the lxd group, so you need to be in that group. If lxc reports permission denied, add yourself, then log in again (or run \"newgrp lxd\") for the group to take effect:"

// lxdJoinGroupCmd adds the invoking user to the lxd group; msgLxdNoRoot
// introduces it.
const lxdJoinGroupCmd = "sudo usermod -aG lxd $USER"

// lxdSocketGuardScript returns the first line of every piped "setup
// lxd"/"setup snapcraft" script, apply and undo: it stops with an
// explanation when socketPath (LXD's socket, see lxdSocketPath) is not
// writable by the user running the script. Without it, a user outside
// the lxd group got only lxc's own errors and, for the -project PATCH
// sent with curl, no message at all (gitlab.com/zygoon/pkgproxy#62).
// test -w on a socket checks connect permission, in dash and bash
// alike, and root passes it, so running the script with sudo keeps
// working.
func lxdSocketGuardScript(ctx context.Context, socketPath string) string {
	return "[ -w " + shellQuote(socketPath) + " ] || " + shellFail("pkgproxyctl setup: "+fmt.Sprintf(l10n.D.Tr(ctx, "cannot use LXD at %s: add yourself to the lxd group (sudo usermod -aG lxd \"$USER\"), then log in again or run \"newgrp lxd\""), socketPath))
}

// lxdGuide returns the guidance printLxdInstructions prints on a TTY in
// apply mode.
func lxdGuide(ctx context.Context, port, project, provisionCmd string) *guide {
	g := &guide{}

	if project != "" {
		g.para(fmt.Sprintf(l10n.D.Tr(ctx, "To make LXD containers in project %q download apt packages, snaps and Go modules through pkgproxy, first find the address they reach this machine at."), project))
		lxdBridgeGuide(ctx, g, project)
		g.para(l10n.D.Tr(ctx, msgLxdAskProvisioning))
		g.code(provisionCmd)

		g.para(fmt.Sprintf(l10n.D.Tr(ctx, "Craft tools such as snapcraft, rockcraft and charmcraft create their project on their first build, so project %q may not exist yet. If \"lxc project show\" says so, create it as they would, with a copy of the default profile of project \"default\":"), project))
		g.code(lxdProjectCreateCmds(project)...)

		g.para(l10n.D.Tr(ctx, msgThenRun))
		g.code(renderProjectCleanupCommand(project), renderProjectPatchCommand(port, project))
		g.para(l10n.D.Tr(ctx, "The first command deletes the base containers that craft tools such as snapcraft keep, so the next build starts from one that uses pkgproxy. The second adds the settings below to the project's default profile and leaves the rest of it alone: they point GOPROXY at pkgproxy, make apt, snapd and the snap command (which fetches the stage-snaps of a craft build) use it, and switch the Ubuntu archives in each container from https to http so their packages can be cached. New builds then use pkgproxy."))
		g.para(l10n.D.Tr(ctx, msgLxdNoRoot))
		g.code(lxdJoinGroupCmd)
		g.para(l10n.D.Tr(ctx, "The settings added to the profile:"))
		g.code(strings.TrimSpace(renderProjectConfig(port)))
		g.para(l10n.D.Tr(ctx, msgLxdImageNotCovered))

		return g
	}

	g.para(l10n.D.Tr(ctx, "To make LXD containers download apt packages, snaps and Go modules through pkgproxy, first find the address they reach this machine at."))
	lxdBridgeGuide(ctx, g, "")
	g.para(l10n.D.Tr(ctx, msgLxdAskProvisioning))
	g.code(provisionCmd)
	g.para(fmt.Sprintf(l10n.D.Tr(ctx, "then save the profile shown at the end as file.yaml, with the address in place of %s, and create or update the %q profile from it:"), lxdHostPlaceholder, defaultLxdProfileName))
	g.code(
		lxdProfileEnsureCmd(),
		fmt.Sprintf("lxc profile edit %s < file.yaml", lxdLocalProfile),
	)
	g.para(l10n.D.Tr(ctx, "Launch containers with both profiles:"))
	g.code(fmt.Sprintf("lxc launch ubuntu:24.04 %smycontainer --profile %s --profile default", lxdLocalRemote, defaultLxdProfileName))
	g.para(l10n.D.Tr(ctx, msgLxdNoRoot))
	g.code(lxdJoinGroupCmd)
	g.para(l10n.D.Tr(ctx, msgLxdImageNotCovered))
	g.para(l10n.D.Tr(ctx, "Profile YAML:"))
	g.code(strings.TrimSpace(renderLxdProfile(lxdHostPlaceholder, port)))

	return g
}

// msgLxdAskProvisioning introduces the provisioning request in both lxd
// apply guides.
const msgLxdAskProvisioning = "Then ask pkgproxy to write the configuration files the containers will use:"

// renderProvisionRemoveCommand returns the curl command that asks
// pkgproxy's own admin API (DELETE /pkgproxy/v1/lxd-provision) to remove
// internal/lxdprovision's files — the undo counterpart of
// renderProvisionCommand, needing no root for the same reason.
func renderProvisionRemoveCommand() string {
	return fmt.Sprintf("curl -sSf -o /dev/null --unix-socket %s -X DELETE http://localhost%s", defaultAdminSocketPath(), adminapi.LXDProvisionPath)
}

// printLxdUndoInstructions writes the commands that reverse printLxdInstructions'
// apply path. If project is non-empty, it unsets the environment.GOPROXY
// config key and removes the two disk devices the apply path's PATCH added
// to that project's default profile (lxc profile unset/device remove — not
// another PATCH — since clearing known keys/devices needs no JSON body and
// sidesteps the full-document-PUT problem the PATCH approach itself exists to
// avoid, see renderProjectPatchCommand). Otherwise it deletes the standalone
// 'pkgproxy' profile, which is separate from LXD's own built-in 'default'
// profile (apply mode attaches both) — nothing needs to be recreated
// afterward, and re-running "setup lxd" later recreates 'pkgproxy' on its own.
// Either way, the host-side provisioning files (internal/lxdprovision) are
// also removed, via the admin API (renderProvisionRemoveCommand) — no root
// needed.
func printLxdUndoInstructions(ctx context.Context, w io.Writer, project string) {
	if !isTerminalWriter(w) {
		_, _ = fmt.Fprintln(w, scriptBegin)
		_, _ = fmt.Fprintln(w, lxdSocketGuardScript(ctx, lxdSocketPath()))

		if project != "" {
			_, _ = fmt.Fprintln(w, renderProjectUndoCommand(project))
		} else {
			_, _ = fmt.Fprintln(w, lxdProfileDeleteCmd())
		}

		_, _ = fmt.Fprintln(w, renderProvisionRemoveCommand())
		_, _ = fmt.Fprintln(w, scriptEnd)

		return
	}

	_, _ = lxdUndoGuide(ctx, project).WriteTo(w)
}

// lxdUndoGuide returns the guidance printLxdUndoInstructions prints on a
// TTY.
func lxdUndoGuide(ctx context.Context, project string) *guide {
	g := &guide{}

	if project != "" {
		g.para(fmt.Sprintf(l10n.D.Tr(ctx, "To stop LXD containers in project %q from using pkgproxy, remove what setup added to its default profile:"), project))
		g.code(
			renderProjectUndoUnsetConfigKeyCommand(configKeyGoProxy, project),
			renderProjectUndoUnsetConfigKeyCommand(configKeySnapAPI, project),
			renderProjectUndoUnsetConfigKeyCommand(configKeyRawLxc, project),
			renderProjectUndoRemoveDeviceCommand(lxdAptDeviceName, project),
			renderProjectUndoRemoveDeviceCommand(lxdSnapdDeviceName, project),
		)
		g.para(l10n.D.Tr(ctx, msgLxdRemoveProvisioning))
		g.code(renderProvisionRemoveCommand())

		return g
	}

	g.para(fmt.Sprintf(l10n.D.Tr(ctx, "To stop LXD containers from using pkgproxy, delete the %q profile:"), defaultLxdProfileName))
	g.code(lxdProfileDeleteCmd())
	g.para(l10n.D.Tr(ctx, msgLxdRemoveProvisioning))
	g.code(renderProvisionRemoveCommand())
	g.para(l10n.D.Tr(ctx, "This fails while a container still uses the profile: remove the profile from those containers first. LXD's own \"default\" profile is not touched."))

	return g
}

// msgLxdRemoveProvisioning introduces the command that removes the
// provisioning files in both lxd undo guides.
const msgLxdRemoveProvisioning = "then remove the provisioning files:"

// lxdProfileDeleteCmd returns the command that deletes the standalone
// pkgproxy profile, if there is one: undoing twice, or before setting up,
// is not an error.
func lxdProfileDeleteCmd() string {
	return fmt.Sprintf("if lxc profile show %s >/dev/null 2>&1; then lxc profile delete %s; fi", lxdLocalProfile, lxdLocalProfile)
}

// lxdProfileEnsureCmd returns the command that creates the standalone
// pkgproxy profile unless it already exists ("lxc profile edit" is not
// "create").
func lxdProfileEnsureCmd() string {
	return fmt.Sprintf("lxc profile show %s >/dev/null 2>&1 || lxc profile create %s", lxdLocalProfile, lxdLocalProfile)
}

// lxdLocalRemote prefixes every LXD object the printed commands name.
// Without it, each lxc command goes to the invoking user's default
// remote, which need not be this machine, while the socket guard and the
// provisioning files are always local: a user whose default remote is a
// server elsewhere got half of the configuration there
// (gitlab.com/zygoon/pkgproxy#67). "local" is a static remote that lxc
// cannot remove or rename, so it always names this machine's LXD.
const lxdLocalRemote = "local:"

// lxdLocalProfile and lxdLocalDefaultProfile name the standalone pkgproxy
// profile and a project's default profile on lxdLocalRemote.
const (
	lxdLocalProfile        = lxdLocalRemote + defaultLxdProfileName
	lxdLocalDefaultProfile = lxdLocalRemote + "default"
)

// renderProjectUndoCommand returns the commands (one per line) that clear
// what renderProjectPatchCommand's PATCH sets on project's default
// profile: its config keys and the two disk devices, run only when the
// project exists. A craft tool's project does not exist until its first
// build (or setup), and every lxc command on a missing project fails with
// "Project not found": undoing before setting up has nothing to undo in
// LXD. Used for the piped path, where no per-line indentation is needed;
// the TTY path renders the same commands via
// renderProjectUndoUnsetConfigKeyCommand/renderProjectUndoRemoveDeviceCommand
// instead, so each can sit on its own indented line.
func renderProjectUndoCommand(project string) string {
	return fmt.Sprintf("if lxc project show %s%s >/dev/null 2>&1; then\n", lxdLocalRemote, project) +
		"  " + renderProjectUndoUnsetConfigKeyCommand(configKeyGoProxy, project) + "\n" +
		"  " + renderProjectUndoUnsetConfigKeyCommand(configKeySnapAPI, project) + "\n" +
		"  " + renderProjectUndoUnsetConfigKeyCommand(configKeyRawLxc, project) + "\n" +
		"  " + renderProjectUndoRemoveDeviceCommand(lxdAptDeviceName, project) + "\n" +
		"  " + renderProjectUndoRemoveDeviceCommand(lxdSnapdDeviceName, project) + "\n" +
		"fi"
}

// configKeyGoProxy, configKeySnapAPI and configKeyRawLxc name the profile
// config keys renderProjectPatchCommand's PATCH sets on a project's
// default profile — shared with renderProjectUndoUnsetConfigKeyCommand so
// the apply and undo paths can't drift onto different key names.
//
// configKeySnapAPI points the snap command run in a container at pkgproxy,
// as the snapd drop-in points snapd: "snap download", which craft-parts
// runs to fetch a part's stage-snaps (rockcraft's pebble part on every
// rock), asks the store itself, reading SNAPPY_FORCE_API_URL from its own
// environment, not snapd's.
const (
	configKeyGoProxy = "environment.GOPROXY"
	configKeySnapAPI = "environment.SNAPPY_FORCE_API_URL"
	configKeyRawLxc  = "raw.lxc"
)

// renderProjectUndoUnsetConfigKeyCommand returns the "lxc profile unset"
// command that clears the named config key (configKeyGoProxy or
// configKeyRawLxc) renderProjectPatchCommand sets on project's default
// profile.
func renderProjectUndoUnsetConfigKeyCommand(key, project string) string {
	return fmt.Sprintf("lxc profile unset %s %s --project %s", lxdLocalDefaultProfile, key, project)
}

// renderProjectUndoRemoveDeviceCommand returns the "lxc profile device
// remove" command that removes the named disk device (lxdAptDeviceName or
// lxdSnapdDeviceName) renderProjectPatchCommand adds to project's default
// profile.
func renderProjectUndoRemoveDeviceCommand(deviceName, project string) string {
	return fmt.Sprintf("if lxc profile device get %s %s type --project %s >/dev/null 2>&1; then lxc profile device remove %s %s --project %s; fi",
		lxdLocalDefaultProfile, deviceName, project, lxdLocalDefaultProfile, deviceName, project)
}

// renderProjectCleanupCommand returns the shell command that deletes any
// stale snapcraft/craft-providers "base-instance" containers in project,
// so pkgproxy's updated default-profile config takes effect on the next
// build instead of an old base instance's already-baked-in environment
// persisting for up to 90 days. No jq dependency: `--format csv -c n`
// prints one bare instance name per line; `-r` skips running `lxc delete`
// at all when there's nothing to clean up.
func renderProjectCleanupCommand(project string) string {
	return fmt.Sprintf("lxc list %s --project %s --format csv -c n | grep base-instance | xargs -r -I{} lxc delete --project %s -f %s{}", lxdLocalRemote, project, project, lxdLocalRemote)
}

// renderProjectPatchCommand returns the lxc query command that PATCHes project's
// default profile with the environment.GOPROXY and raw.lxc config keys and
// the two apt/snapd disk devices (lxdDevicesJSON) in one request. A PATCH —
// not `lxc profile edit`, a full-document PUT — is required here: LXD
// refuses to replace a profile wholesale while instances still reference
// it, but a PATCH touching only these config/device keys is allowed, merges
// with (rather than replacing) any config/devices already on that profile,
// and works even while a real instance depends on that profile's root disk
// device — live-verified directly (see internal/lxdprovision.WriteFiles). See
// docs/design/build-containers.md §16.7 and gitlab.com/zygoon/pkgproxy#16.
// It goes through lxc query on lxdLocalRemote, like every other LXD call
// the scripts make, rather than curl on LXD's socket: one client and one
// remote for the whole script, and LXD's own error message instead of
// curl's bare HTTP status (gitlab.com/zygoon/pkgproxy#67).
// The GOPROXY host is the bridge address the script found, in lxdHostVar.
func renderProjectPatchCommand(port, project string) string {
	goProxy := goProxyEnvValue(lxdHostSentinel, port)
	patchJSON := fmt.Sprintf(`{"config": {%s: %s, %s: %s, %s: %s}, "devices": %s}`,
		mustQuoteJSON(configKeyGoProxy), mustQuoteJSON(goProxy),
		mustQuoteJSON(configKeySnapAPI), mustQuoteJSON(snapAPIEnvValue(lxdHostSentinel, port)),
		mustQuoteJSON(configKeyRawLxc), mustQuoteJSON(lxdRawLxcConfig()),
		lxdDevicesJSON())

	return spliceHostSingleQuoted(fmt.Sprintf("lxc query -X PATCH -d '%s' '%s/1.0/profiles/default?project=%s'",
		patchJSON, lxdLocalRemote, project))
}

// lxdProfileTemplate is the YAML LXD profile that routes apt, snap, and go
// module traffic through pkgproxy: environment.GOPROXY (an LXD profile
// config key — see goProxyEnvValue) for go, raw.lxc (see lxdRawLxcConfig)
// for the https-rewrite pre-start hook, and two disk devices for apt/snapd,
// bind-mounting host-side files (see internal/lxdprovision) into the container:
//   - aptConfPath, bind-mounted from lxdprovision.AptConfPath()
//   - snapdConfPath, bind-mounted from lxdprovision.SnapdConfPath()
//
// %s placeholders: goProxyEnvValue, snapAPIEnvValue, lxdRawLxcConfig, lxdAptDeviceName, lxdprovision.AptConfPath, aptConfPath, lxdSnapdDeviceName, lxdprovision.SnapdConfPath, snapdConfPath (in that order).
const lxdProfileTemplate = `name: pkgproxy
description: Routes apt, snap, and go module traffic through a local pkgproxy instance
config:
    environment.GOPROXY: %s
    environment.SNAPPY_FORCE_API_URL: %s
    raw.lxc: %s
devices:
    %s:
        type: disk
        source: %s
        path: %s
    %s:
        type: disk
        source: %s
        path: %s
`

// renderProjectConfig fills lxdProjectConfigTemplate for use with a
// project's default profile, for display: the host is lxdHostRef.
func renderProjectConfig(port string) string {
	goProxy := goProxyEnvValue(lxdHostRef, port)

	return fmt.Sprintf(lxdProjectConfigTemplate,
		goProxy, snapAPIEnvValue(lxdHostRef, port), lxdRawLxcConfig(),
		lxdAptDeviceName, lxdprovision.AptConfPath(), aptConfPath,
		lxdSnapdDeviceName, lxdprovision.SnapdConfPath(), snapdConfPath)
}

// goProxyEnvValue returns the GOPROXY value for an LXD profile's
// environment.GOPROXY config key, given a bare host[:port] and port
// string (see addrPort) — e.g. "http://10.0.0.1:3142/go,direct". Unlike
// apt/snapd, which need a file the client daemon reads, the go command
// picks up GOPROXY straight from the process environment, and LXD's own
// "environment.<NAME>" profile config key sets that for every process in
// the container regardless of shell/session — live-verified against a
// real LXD container (`lxc exec` with no login shell involved) before
// this was wired in; see docs/design/build-containers.md §16.6.
func goProxyEnvValue(host, port string) string {
	return fmt.Sprintf("http://%s%s%s,direct", host, port, gomod.DefaultBasePath)
}

// snapAPIEnvValue returns the value of configKeySnapAPI, the pkgproxy at
// host and port, as the snapd drop-in in the container names it
// (lxdprovision.WriteFiles).
func snapAPIEnvValue(host, port string) string {
	return "http://" + host + port
}

// renderLxdProfile fills lxdProfileTemplate with the host and port values,
// port in addrPort's form (":3142"): the port of -addr, or of the running
// daemon, as for the project variant, not always the default one
// (gitlab.com/zygoon/pkgproxy#71). lxdProfileEditCmd passes
// lxdHostSentinel as host.
func renderLxdProfile(host, port string) string {
	goProxy := goProxyEnvValue(host, port)

	return fmt.Sprintf(lxdProfileTemplate,
		goProxy, snapAPIEnvValue(host, port), lxdRawLxcConfig(),
		lxdAptDeviceName, lxdprovision.AptConfPath(), aptConfPath,
		lxdSnapdDeviceName, lxdprovision.SnapdConfPath(), snapdConfPath)
}

// lxdProjectConfigTemplate is the YAML config section for an LXD project's default profile.
// Unlike a standalone profile, this only contains the `config:`/`devices:` keys —
// it's meant for display alongside the PATCH request renderProjectPatchCommand
// actually sends (see printLxdInstructions' "Config applied (for reference)"),
// not for a `lxc profile edit`, which would replace the profile's existing
// devices wholesale.
// %s placeholders: goProxyEnvValue, snapAPIEnvValue, lxdRawLxcConfig, lxdAptDeviceName, lxdprovision.AptConfPath, aptConfPath, lxdSnapdDeviceName, lxdprovision.SnapdConfPath, snapdConfPath (in that order).
const lxdProjectConfigTemplate = `config:
    environment.GOPROXY: %s
    environment.SNAPPY_FORCE_API_URL: %s
    raw.lxc: %s
devices:
    %s:
        type: disk
        source: %s
        path: %s
    %s:
        type: disk
        source: %s
        path: %s
`

// defaultLxdProfileName is the name of the standalone LXD profile
// `pkgproxyctl setup lxd` (without -project) prints commands for.
const defaultLxdProfileName = "pkgproxy"

// addrPort extracts the port from an address like ":3142", "host:3142",
// or "[::1]:3142", returning it as a string suitable for appending to a
// hostname (e.g. ":3142"). net.SplitHostPort (not a bare strings.Cut on
// the first ":") is required for this to handle IPv6 bracket notation
// correctly — an address like "[::1]:3143" (a valid Go listen address,
// and a real one once -lxd-tls-addr could name any host:port) has
// colons inside the brackets that a first-colon split cuts through,
// yielding a garbled "port".
func addrPort(addr string) string {
	if _, port, err := net.SplitHostPort(addr); err == nil && port != "" {
		return ":" + port
	}

	return defaultListenAddr
}

// lxdSnapSocketPath is where the snap install of LXD (the default on
// Ubuntu) puts its unix socket.
const lxdSnapSocketPath = "/var/snap/lxd/common/lxd/unix.socket"

// lxdSocketPaths lists where LXD's unix socket may be, in the order
// lxdSocketPath tries them: the snap install (the default), then a
// deb/package install. A variable so that tests can point it elsewhere.
var lxdSocketPaths = []string{lxdSnapSocketPath, "/var/lib/lxd/unix.socket"}

// lxdSocketPath returns the path to LXD's unix socket, for the scripts'
// socket guard (lxdSocketGuardScript). pkgproxyctl only looks for it; it
// never connects to it (see lxdbridge.go).
func lxdSocketPath() string {
	for _, p := range lxdSocketPaths {
		if fi, err := os.Stat(p); err == nil && (fi.Mode()&os.ModeSocket) != 0 {
			return p
		}
	}

	return lxdSnapSocketPath
}

// mustQuoteJSON wraps a string as a JSON-escaped string literal for embedding in JSON.
func mustQuoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
