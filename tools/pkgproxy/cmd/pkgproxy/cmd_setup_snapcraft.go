// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// snapcraftLXDProject is the LXD project name craft-providers/snapcraft uses by
// default for build containers. It's hardcoded here because "snapcraft pack"
// always creates and operates within this well-known project, so there's no
// reason to make it configurable — unlike a generic "setup lxd -project <name>"
// invocation where the operator picks an arbitrary name.
const snapcraftLXDProject = "snapcraft"

// ctlSetupSnapcraftCmd implements "pkgproxyctl setup snapcraft": configure LXD
// build containers launched by craft-providers/snapcraft (the default "snapcraft"
// LXD project) to route apt, snap store API, and go module traffic through
// pkgproxy. It hardwires printLxdInstructions' -project logic to
// snapcraftLXDProject so users who run "snapcraft pack" — and never interact
// with LXD directly — get correct instructions without needing to know
// craft-providers' project naming convention, or pass -project themselves.
// See docs/design/build-containers.md §16.7 for why a PATCH command (not a full profile edit)
// is used.
type ctlSetupSnapcraftCmd struct {
	addr string
	undo bool
}

func (cmd *ctlSetupSnapcraftCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "print how to make snapcraft's LXD builds download through pkgproxy")
}

func (cmd *ctlSetupSnapcraftCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	addAddrFlag(ctx, fl, &cmd.addr)
	addUndoFlag(ctx, fl, &cmd.undo)

	return fl
}

func (cmd *ctlSetupSnapcraftCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printSetupUsage(ctx, fl, l10n.D.Tr(ctx, "Print how to make the LXD build containers of snapcraft download through pkgproxy."))
}

func (cmd *ctlSetupSnapcraftCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	return runCraftSetup(ctx, fl, &cmd.addr, snapcraftLXDProject, cmd.undo)
}

// runCraftSetup is the RunFlag of "setup snapcraft", "setup rockcraft"
// and "setup charmcraft": "setup lxd -project" for the project the craft
// tool builds in, which craft-providers names after the tool.
func runCraftSetup(ctx context.Context, fl *flag.FlagSet, addr *string, project string, undo bool) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	applyDaemonInfo(ctx, fl, addr, nil)

	_, stdout, _ := cmdr.Stdio(ctx)

	// The bridge address is not pkgproxyctl's to find: the script asks
	// LXD for it (lxdBridgeDetectScript).
	printLxdInstructions(ctx, stdout, addrPort(*addr), project, undo)

	return nil
}

func (cmd *ctlSetupSnapcraftCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}
