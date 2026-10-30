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

// rockcraftLXDProject is the LXD project rockcraft builds in: craft-application
// gives craft-providers' LXD provider the application's name.
const rockcraftLXDProject = "rockcraft"

// ctlSetupRockcraftCmd implements "pkgproxyctl setup rockcraft": "setup lxd
// -project rockcraft", so that the LXD build containers of "rockcraft pack"
// download apt packages, snaps and Go modules through pkgproxy, as "setup
// snapcraft" does for snapcraft (docs/design/build-containers.md §16.7).
type ctlSetupRockcraftCmd struct {
	addr string
	undo bool
}

func (cmd *ctlSetupRockcraftCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "print how to make rockcraft's LXD builds download through pkgproxy")
}

func (cmd *ctlSetupRockcraftCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	addAddrFlag(ctx, fl, &cmd.addr)
	addUndoFlag(ctx, fl, &cmd.undo)

	return fl
}

func (cmd *ctlSetupRockcraftCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printSetupUsage(ctx, fl, l10n.D.Tr(ctx, "Print how to make the LXD build containers of rockcraft download through pkgproxy."))
}

func (cmd *ctlSetupRockcraftCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	return runCraftSetup(ctx, fl, &cmd.addr, rockcraftLXDProject, cmd.undo)
}

func (cmd *ctlSetupRockcraftCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}
