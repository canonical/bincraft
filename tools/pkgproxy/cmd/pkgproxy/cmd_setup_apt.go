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

// ctlSetupAptCmd implements "pkgproxyctl setup apt": print copy-paste-ready
// instructions for pointing an apt client at pkgproxy's forward proxy. When
// stdout is a TTY, prints human-friendly guidance; when piped (e.g. `... | sh`),
// prints only the executable commands so it works as a one-liner.
type ctlSetupAptCmd struct {
	addr string
	undo bool
}

func (cmd *ctlSetupAptCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "print how to make apt download through pkgproxy")
}

func (cmd *ctlSetupAptCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	addAddrFlag(ctx, fl, &cmd.addr)
	addUndoFlag(ctx, fl, &cmd.undo)

	return fl
}

func (cmd *ctlSetupAptCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printSetupUsage(ctx, fl, l10n.D.Tr(ctx, "Print how to make apt download through pkgproxy."))
}

func (cmd *ctlSetupAptCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	applyDaemonInfo(ctx, fl, &cmd.addr, nil)

	_, stdout, _ := cmdr.Stdio(ctx)
	printAptInstructions(ctx, stdout, cmd.addr, cmd.undo)

	return nil
}

func (cmd *ctlSetupAptCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// printAptInstructions writes copy-paste-ready apt configuration to w, or
// (when undo is true) the commands that remove it. When isTerminalWriter
// returns false (stdout is not a TTY), only executable commands are
// printed so the output can be piped to `sh` for automated setup.
func printAptInstructions(ctx context.Context, w io.Writer, addr string, undo bool) {
	base := proxyBaseURL(addr)

	if !isTerminalWriter(w) {
		printScript(w, aptScript(base, undo))

		return
	}

	_, _ = aptGuide(ctx, base, undo).WriteTo(w)
}

// aptScript returns the shell script (valid POSIX sh, run as root) that
// points apt at the pkgproxy reachable at base, or (when undo is true)
// removes that configuration again. An apt older than aptRetryDelayFixedIn
// also gets aptNoRetryDelayConf, in the same file, so undoing removes it too.
func aptScript(base string, undo bool) []string {
	if undo {
		return []string{rmFileCmd(aptConfPath)}
	}

	return []string{
		"mkdir -p /etc/apt/apt.conf.d",
		writeFileCmd(aptProxyConf(base), aptConfPath),
		"if " + aptOldAptCond + "; then echo " + shellQuote(aptNoRetryDelayConf) + " >> " + aptConfPath + "; fi",
	}
}

// aptGuide returns the guidance printAptInstructions prints on a TTY.
func aptGuide(ctx context.Context, base string, undo bool) *guide {
	g := &guide{}

	if undo {
		g.para(fmt.Sprintf(l10n.D.Tr(ctx, "To stop apt from using pkgproxy, remove %s on each client:"), aptConfPath))
		g.code(rmFileCmd(aptConfPath))

		return g
	}

	g.para(fmt.Sprintf(l10n.D.Tr(ctx, "To cache apt packages with pkgproxy, add this to %s on each client:"), aptConfPath))
	g.code(aptProxyConf(base))
	g.para(aptOldAptAdvice(ctx))
	g.para(l10n.D.Tr(ctx, "This makes apt download plain HTTP sources through pkgproxy, which caches them. HTTPS sources keep working but pass through uncached. Your sources.list entries stay as they are."))

	return g
}
