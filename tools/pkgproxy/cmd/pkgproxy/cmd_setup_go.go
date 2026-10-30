// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"io"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"

	"gitlab.com/zygoon/pkgproxy/internal/gomod"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// ctlSetupGoCmd implements "pkgproxyctl setup go": print copy-paste-ready
// instructions for pointing the go command's GOPROXY at pkgproxy's go module
// proxy endpoint.
type ctlSetupGoCmd struct {
	addr     string
	basePath string
	undo     bool
}

func (cmd *ctlSetupGoCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "print how to make the go command fetch modules through pkgproxy")
}

func (cmd *ctlSetupGoCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	addAddrFlag(ctx, fl, &cmd.addr)
	fl.StringVar(&cmd.basePath, basePathFlagName, gomod.DefaultBasePath, l10n.D.Tr(ctx, "pkgproxy's -go-base-path"))
	addUndoFlag(ctx, fl, &cmd.undo)

	return fl
}

func (cmd *ctlSetupGoCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printSetupUsage(ctx, fl, l10n.D.Tr(ctx, "Print how to make the go command fetch modules through pkgproxy."))
}

func (cmd *ctlSetupGoCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	applyDaemonInfo(ctx, fl, &cmd.addr, nil)

	_, stdout, _ := cmdr.Stdio(ctx)
	printGoInstructions(ctx, stdout, cmd.addr, cmd.basePath, cmd.undo)

	return nil
}

func (cmd *ctlSetupGoCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// printGoInstructions writes copy-paste-ready GOPROXY configuration to w, or
// (when undo is true) the command that unsets it. When isTerminalWriter
// returns false (stdout is not a TTY), only the executable `go env` command
// is printed so the output can be piped to `sh` for automated setup. `go
// env -w`/`-u` write to the invoking user's own go env file ($GOENV,
// normally ~/.config/go/env — go has no root-owned, system-wide config file
// it reads automatically), so this must run as the user whose builds should
// use pkgproxy, not as root.
func printGoInstructions(ctx context.Context, w io.Writer, addr, basePath string, undo bool) {
	goURL := goProxyURL(addr, basePath)

	if !isTerminalWriter(w) {
		printScript(w, goScript(goURL, undo))

		return
	}

	_, _ = goGuide(ctx, goURL, undo).WriteTo(w)
}

// goScript returns the shell script (valid POSIX sh, run as the user whose
// builds should use pkgproxy) that persists GOPROXY pointing at goURL, or
// (when undo is true) unsets it again.
func goScript(goURL string, undo bool) []string {
	if undo {
		return []string{goEnvUnsetScript}
	}

	return []string{"go env -w GOPROXY=" + goProxyValue(goURL)}
}

// goEnvUnsetScript runs goEnvUnsetCmd only when the user's go env file
// exists: without one, which is so for a user who never ran go env -w,
// go env -u fails ("reading go env config: no such file or directory")
// although there is nothing to undo. With GOENV=off, go env GOENV names
// no file either. Undoing twice, or before setting up, then changes
// nothing and succeeds.
const goEnvUnsetScript = `if goenv=$(go env GOENV) && [ -f "$goenv" ]; then ` + goEnvUnsetCmd + `; fi`

// goEnvUnsetCmd removes a GOPROXY persisted with go env -w.
const goEnvUnsetCmd = "go env -u GOPROXY"

// goGuide returns the guidance printGoInstructions prints on a TTY.
func goGuide(ctx context.Context, goURL string, undo bool) *guide {
	g := &guide{}

	if undo {
		g.para(l10n.D.Tr(ctx, "To stop using pkgproxy for Go modules, unset GOPROXY:"))
		g.code(goEnvUnsetCmd)
		g.para(l10n.D.Tr(ctx, "If you set GOPROXY with \"export\" instead, remove that line from your shell or CI configuration."))

		return g
	}

	g.para(l10n.D.Tr(ctx, "To cache Go modules with pkgproxy, set GOPROXY for your user:"))
	g.code("go env -w GOPROXY=" + goProxyValue(goURL))
	g.para(l10n.D.Tr(ctx, "or only for one shell or CI job:"))
	g.code("export GOPROXY=" + goProxyValue(goURL))
	g.para(l10n.D.Tr(ctx, "With \",direct\" at the end, go fetches a module straight from its source when pkgproxy cannot serve it. Leave GOSUMDB as it is: go still checks modules against its checksum database, and pkgproxy checks them too before caching them."))

	return g
}
