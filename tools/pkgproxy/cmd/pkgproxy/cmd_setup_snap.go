// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// ctlSetupSnapCmd implements "pkgproxyctl setup snap": print copy-paste-ready
// instructions for pointing a snapd client at pkgproxy's reverse-relay endpoint.
type ctlSetupSnapCmd struct {
	addr string
	undo bool
}

func (cmd *ctlSetupSnapCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "print how to make snapd download snaps through pkgproxy")
}

func (cmd *ctlSetupSnapCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	addAddrFlag(ctx, fl, &cmd.addr)
	addUndoFlag(ctx, fl, &cmd.undo)

	return fl
}

func (cmd *ctlSetupSnapCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printSetupUsage(ctx, fl, l10n.D.Tr(ctx, "Print how to make snapd download snaps through pkgproxy."))
}

func (cmd *ctlSetupSnapCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	applyDaemonInfo(ctx, fl, &cmd.addr, nil)

	_, stdout, _ := cmdr.Stdio(ctx)
	printSnapInstructions(ctx, stdout, cmd.addr, cmd.undo)

	return nil
}

func (cmd *ctlSetupSnapCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// printSnapInstructions writes copy-paste-ready snapd configuration to w, or
// (when undo is true) the commands that remove it. When isTerminalWriter
// returns false (stdout is not a TTY), only executable commands are
// printed so the output can be piped to `sh` for automated setup.
func printSnapInstructions(ctx context.Context, w io.Writer, addr string, undo bool) {
	base := proxyBaseURL(addr)

	if !isTerminalWriter(w) {
		printScript(w, snapScript(base, undo))

		return
	}

	_, _ = snapGuide(ctx, base, undo).WriteTo(w)
}

// snapScript returns the shell script (valid POSIX sh, run as root) that
// points snapd at the pkgproxy reachable at base and restarts it, or
// (when undo is true) removes that configuration and restarts it.
func snapScript(base string, undo bool) []string {
	var lines []string

	if undo {
		lines = append(lines, rmFileCmd(snapdConfPath))
	} else {
		dropIn := snapdDropIn(base)

		lines = append(lines,
			"mkdir -p "+snapdConfDir,
			writeFileCmd(dropIn[0], snapdConfPath),
			"echo "+shellQuote(dropIn[1])+" >> "+snapdConfPath)
	}

	return append(lines, systemctlDaemonReloadCmd, systemctlRestartSnapdCmd)
}

// snapGuide returns the guidance printSnapInstructions prints on a TTY.
func snapGuide(ctx context.Context, base string, undo bool) *guide {
	g := &guide{}

	if undo {
		g.para(fmt.Sprintf(l10n.D.Tr(ctx, "To stop snapd from using pkgproxy, remove %s on each client:"), snapdConfPath))
		g.code(rmFileCmd(snapdConfPath))
	} else {
		g.para(fmt.Sprintf(l10n.D.Tr(ctx, "To cache snap packages and assertions with pkgproxy, create %s on each client:"), snapdConfPath))
		g.code(snapdDropIn(base)...)
	}

	g.para(l10n.D.Tr(ctx, msgThenRun))
	g.code("sudo "+systemctlDaemonReloadCmd, "sudo "+systemctlRestartSnapdCmd)

	if !undo {
		g.para(l10n.D.Tr(ctx, "snapd then downloads snaps and assertions through pkgproxy, which caches them."))
	}

	return g
}
