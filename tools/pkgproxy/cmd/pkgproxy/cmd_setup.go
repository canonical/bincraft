// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/router"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
)

// ctlSetupCmd implements "pkgproxyctl setup", dispatching to per-client
// setup subcommands — apt (cmd_setup_apt.go), snap (cmd_setup_snap.go), go
// (cmd_setup_go.go), docker (cmd_setup_docker.go), lxd (cmd_setup_lxd.go), lxd-remote
// (cmd_setup_lxd_remote.go). It wraps a router.Cmd rather than registering
// that router directly so it can supply a OneLiner: a bare router.Cmd only
// shows a one-liner in its parent's help listing via OneLinerText, which
// router.Cmd itself never sets when embedded as a value rather than through
// a wrapper like this one.
type ctlSetupCmd struct {
	router *router.Cmd
}

// aptSetupSubcommandName, snapSetupSubcommandName, goSetupSubcommandName,
// dockerSetupSubcommandName, lxdSetupSubcommandName, lxdRemoteSetupSubcommandName and
// snapcraftSetupSubcommandName are "pkgproxyctl setup"'s children's names,
// both as the router.Cmd map key and its Order entry. lxd and lxd-remote are
// deliberately separate commands, not one with a flag: "lxd" configures LXD
// containers as clients of pkgproxy's apt/snap/go endpoints (a profile
// with disk devices, a pre-start hook and environment.GOPROXY), while "lxd-remote" configures LXD itself to use
// pkgproxy as a cached image-server remote (`lxc remote add`) — different
// direction, different audience, easy to confuse if merged.
const (
	aptSetupSubcommandName        = "apt"
	snapSetupSubcommandName       = "snap"
	goSetupSubcommandName         = "go"
	dockerSetupSubcommandName     = "docker"
	lxdSetupSubcommandName        = "lxd"
	lxdRemoteSetupSubcommandName  = "lxd-remote"
	snapcraftSetupSubcommandName  = "snapcraft"
	rockcraftSetupSubcommandName  = "rockcraft"
	charmcraftSetupSubcommandName = "charmcraft"
)

// newCtlSetupCmd builds pkgproxyctl's "setup" subcommand tree, which
// contains client-specific configuration helpers (apt, snap, go, lxd,
// lxd-remote, snapcraft, rockcraft, charmcraft). Each child prints the
// exact config needed to point that tool at pkgproxy. The snapcraft,
// rockcraft and charmcraft subcommands wrap lxd's -project logic, each
// hardwiring the LXD project its tool builds in, so users who run
// "snapcraft pack", "rockcraft pack" or "charmcraft pack" get correct
// instructions without needing to know craft-providers' project naming.
func newCtlSetupCmd() *ctlSetupCmd {
	return &ctlSetupCmd{router: &router.Cmd{
		Commands: map[string]cmdr.Cmd{
			aptSetupSubcommandName:        &ctlSetupAptCmd{},
			snapSetupSubcommandName:       &ctlSetupSnapCmd{},
			goSetupSubcommandName:         &ctlSetupGoCmd{},
			dockerSetupSubcommandName:     &ctlSetupDockerCmd{},
			lxdSetupSubcommandName:        &ctlSetupLxdCmd{},
			lxdRemoteSetupSubcommandName:  &ctlSetupLxdRemoteCmd{},
			snapcraftSetupSubcommandName:  &ctlSetupSnapcraftCmd{},
			rockcraftSetupSubcommandName:  &ctlSetupRockcraftCmd{},
			charmcraftSetupSubcommandName: &ctlSetupCharmcraftCmd{},
		},
		Order: []string{aptSetupSubcommandName, snapSetupSubcommandName, goSetupSubcommandName, dockerSetupSubcommandName, lxdSetupSubcommandName, lxdRemoteSetupSubcommandName, snapcraftSetupSubcommandName, rockcraftSetupSubcommandName, charmcraftSetupSubcommandName},
	}}
}

func (cmd *ctlSetupCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "print how to make apt, snapd, go, Docker and LXD use pkgproxy")
}

func (cmd *ctlSetupCmd) Run(ctx context.Context, args []string) error {
	err := cmd.router.Run(ctx, args)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		if _, stdout, _ := cmdr.Stdio(ctx); !isTerminalWriter(stdout) {
			// Piped to sh, a setup that fails before it prints its
			// script would give sh nothing to run, and sh would succeed:
			// make it fail too. The error itself is on stderr.
			_, _ = fmt.Fprintln(stdout, scriptFailed)
		}
	}

	return err
}

// scriptFailed is what a "pkgproxyctl setup" command that fails prints to
// a pipe, so that "pkgproxyctl setup X | sh" fails as it did.
const scriptFailed = "exit 1"

// addAddrFlag registers the "-addr" flag every "pkgproxyctl setup"
// subcommand has: the address of pkgproxy its printed setup names.
// applyDaemonInfo replaces the default with the running daemon's.
func addAddrFlag(ctx context.Context, fl *flag.FlagSet, addr *string) {
	fl.StringVar(addr, logKeyAddr, defaultListenAddr, l10n.D.Tr(ctx, "pkgproxy's -addr; taken from the running pkgproxy when not given"))
}

// applyDaemonInfo replaces -addr's default, and -lxd-tls-addr's when
// lxdTLSAddr is not nil, with what the running daemon reports on its stats
// socket (statsapi.Info), so that setup prints instructions for the ports
// the daemon actually listens on. A flag given on the command line wins.
// When the daemon can't be reached the built-in defaults stay: setup must
// still work before the daemon is up, or on another machine.
func applyDaemonInfo(ctx context.Context, fl *flag.FlagSet, addr, lxdTLSAddr *string) {
	explicit := map[string]bool{}

	fl.Visit(func(f *flag.Flag) { explicit[f.Name] = true })

	if explicit[logKeyAddr] && (lxdTLSAddr == nil || explicit[lxdTLSAddrFlagName]) {
		return
	}

	var info statsapi.Info

	client := &ctlClient{socketPath: defaultStatsSocketPath()}
	if err := client.getJSON(ctx, statsapi.InfoPath, &info); err != nil {
		return
	}

	if !explicit[logKeyAddr] && info.Addr != "" {
		*addr = info.Addr
	}

	if lxdTLSAddr != nil && !explicit[lxdTLSAddrFlagName] && info.LXDTLSAddr != "" {
		*lxdTLSAddr = info.LXDTLSAddr
	}
}

// printSetupUsage is the help of every "pkgproxyctl setup" subcommand:
// what it sets up, as what (already translated), and how its output
// changes between a terminal and a pipe.
func printSetupUsage(ctx context.Context, fl *flag.FlagSet, what string) {
	printUsage(ctx, fl, usageNoArgs(ctx, fl), describe(what,
		l10n.D.Tr(ctx, "On a terminal it explains each step. Otherwise it prints only the commands, ready to be piped to sh.")))
}

// basePathFlagName is "-base-path"'s flag name, shared by "setup go" and
// "setup lxd-remote", which both derive a client-facing URL from
// pkgproxy's own base-path flag for that side.
const basePathFlagName = "base-path"

// undoFlagName is "-undo"'s flag name, and also the query parameter that
// asks the setup page for an undo script (see withSetupPage).
const undoFlagName = "undo"

// addUndoFlag registers the "-undo" flag shared by every "pkgproxyctl
// setup" subcommand (apt, snap, go, lxd, snapcraft): print the commands
// that reverse this setup instead of applying it.
func addUndoFlag(ctx context.Context, fl *flag.FlagSet, undo *bool) {
	fl.BoolVar(undo, undoFlagName, false, l10n.D.Tr(ctx, "print commands to undo this setup instead of applying it"))
}

// rmFileCmd returns the shell command every setup subcommand's undo path
// uses to remove the config file its apply path created.
func rmFileCmd(path string) string {
	return "rm -f " + path
}

// writeFileCmd returns the shell command a setup subcommand's piped apply
// path uses to (over)write path with a single line.
func writeFileCmd(line, path string) string {
	return "echo " + shellQuote(line) + " > " + path
}

// printScript writes the lines of a shell script to w, one per line, in
// one block (scriptBegin): the piped output of every "pkgproxyctl setup"
// subcommand. A script of no lines is written as nothing, as a block with
// no command in it is not valid sh.
func printScript(w io.Writer, lines []string) {
	if len(lines) == 0 {
		return
	}

	_, _ = fmt.Fprintln(w, scriptBegin)

	for _, line := range lines {
		_, _ = fmt.Fprintln(w, line)
	}

	_, _ = fmt.Fprintln(w, scriptEnd)
}

// scriptBegin and scriptEnd enclose every piped script in one compound
// command, which sh reads to its end before it runs any of it.
// Read from a pipe, sh otherwise reads a line at a time, and a command
// that reads its stdin takes the rest of the script: lxc profile create,
// run while stdin is not a terminal, reads the profile's YAML from it, and
// so took the lines after it ("yaml: line 2: mapping values are not
// allowed in this context").
const (
	scriptBegin = "{"
	scriptEnd   = "}"
)

// isTerminalWriter returns true if w is an *os.File referring to a terminal,
// false for pipes/files and for any other io.Writer (e.g. a buffer injected
// via cmdr.WithStdio for testing). Shared by every setup subcommand's
// print*Instructions function to decide between human-friendly guidance and
// piped-only executable commands.
func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}

	fi, err := f.Stat()
	if err != nil {
		return false
	}

	return (fi.Mode() & os.ModeCharDevice) != 0
}
