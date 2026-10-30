// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"io"
	"net/url"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/simplestreams"
)

// ctlSetupLxdRemoteCmd implements "pkgproxyctl setup lxd-remote": print
// copy-paste-ready `lxc remote add` commands that point LXD itself at
// pkgproxy's cached copy of one or more simplestreams image-server
// remotes. Distinct from "pkgproxyctl setup lxd" (cmd_setup_lxd.go),
// which configures the opposite direction — LXD containers as clients of
// pkgproxy's apt/snap/go endpoints.
type ctlSetupLxdRemoteCmd struct {
	addr     string
	basePath string
	tlsAddr  string
	remotes  lxdRemoteFlag
	undo     bool
}

func (cmd *ctlSetupLxdRemoteCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "print how to add pkgproxy as a caching LXD image server")
}

func (cmd *ctlSetupLxdRemoteCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	addAddrFlag(ctx, fl, &cmd.addr)
	fl.StringVar(&cmd.basePath, basePathFlagName, simplestreams.DefaultBasePath, l10n.D.Tr(ctx, "pkgproxy's -lxd-base-path"))
	fl.StringVar(&cmd.tlsAddr, lxdTLSAddrFlagName, defaultLxdTLSAddr, l10n.D.Tr(ctx, "pkgproxy's -lxd-tls-addr; taken from the running pkgproxy when not given"))
	fl.Var(&cmd.remotes, lxdRemoteFlagName, lxdRemoteFlagUsage(ctx))
	addUndoFlag(ctx, fl, &cmd.undo)

	return fl
}

func (cmd *ctlSetupLxdRemoteCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printSetupUsage(ctx, fl, l10n.D.Tr(ctx, "Print how to add pkgproxy as a caching LXD image server."))
}

func (cmd *ctlSetupLxdRemoteCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	applyDaemonInfo(ctx, fl, &cmd.addr, &cmd.tlsAddr)

	_, stdout, _ := cmdr.Stdio(ctx)

	remotes, err := resolveLxdRemotes(cmd.remotes)
	if err != nil {
		return err
	}

	printLxdRemoteInstructions(ctx, stdout, cmd.addr, cmd.basePath, cmd.tlsAddr, remotes, cmd.undo)

	return nil
}

func (cmd *ctlSetupLxdRemoteCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// printLxdRemoteInstructions writes the copy-paste-ready shell script
// (see lxdRemoteInstructionLines) that converges every entry in remotes
// on pkgproxy's cache and pins pkgproxy's certificate for it, or (when
// undo is true) the commands that remove those of them that point at
// pkgproxy, or point them back at their real upstream (see
// lxdRemoteUndoLines). When isTerminalWriter returns false (stdout is not
// a TTY), only the executable lines are printed so the output can be
// piped to `sh`. Remotes are listed in name order for deterministic
// output.
func printLxdRemoteInstructions(ctx context.Context, w io.Writer, addr, basePath, tlsAddr string, remotes map[string]*url.URL, undo bool) {
	base, ok := lxdRemoteBaseURL(addr, tlsAddr)
	if !ok {
		if isTerminalWriter(w) {
			g := &guide{}
			g.para(l10n.D.Tr(ctx, "There is nothing to print while -lxd-tls-addr is \"off\": lxc only accepts image servers over HTTPS. Pass the -lxd-tls-addr pkgproxy listens on."))
			_, _ = g.WriteTo(w)
		}

		return
	}

	lines := lxdRemoteInstructionLines(ctx, base, basePath, lxdCertDownloadURL(addr), remotes, undo)

	if !isTerminalWriter(w) {
		printScript(w, lines)

		return
	}

	_, _ = lxdRemoteGuide(ctx, lines, undo).WriteTo(w)
}

// lxdRemoteGuide returns the guidance printLxdRemoteInstructions prints
// on a TTY, around the script lines from lxdRemoteInstructionLines (nil
// when no remote is configured).
func lxdRemoteGuide(ctx context.Context, lines []string, undo bool) *guide {
	g := &guide{}

	if len(lines) == 0 {
		g.para(l10n.D.Tr(ctx, "No LXD image servers are configured (see -lxd-remote), so there is nothing to print."))

		return g
	}

	if undo {
		g.para(l10n.D.Tr(ctx, "To stop using pkgproxy for these LXD image servers, run the commands below. They remove each of these remotes that points at pkgproxy, and the certificate pinned for it, except those that craft tools such as snapcraft add on their own, which they point back at the real server. A remote that does not point at pkgproxy is left alone."))
		g.code(lines...)

		return g
	}

	g.para(l10n.D.Tr(ctx, "To cache LXD images with pkgproxy, add it as a remote for each image server you use, and trust its self-signed certificate. \"lxc remote add --accept-certificate\" does not do that for image servers, so these commands put the certificate where lxc looks for it. A remote that already exists under one of these names, such as craft-com.ubuntu.cloud-buildd added by snapcraft, is pointed at pkgproxy; \"-undo\" points it back."))
	g.para(l10n.D.Tr(ctx, "Run this as the user who runs lxc or snapcraft, not with sudo: it changes that user's own lxc configuration, and under sudo it would change root's instead, so the commands refuse to run under sudo. Logged in as root, root is that user."))
	g.code(lines...)
	g.para(l10n.D.Tr(ctx, "Launch images from a cached remote the same way as from the real one, for example:"))
	g.code("lxc launch pkgproxy-ubuntu:24.04 my-container")

	return g
}
