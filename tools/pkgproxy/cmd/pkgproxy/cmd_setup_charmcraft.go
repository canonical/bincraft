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

// charmcraftLXDProject is the LXD project charmcraft builds in: craft-application
// gives craft-providers' LXD provider the application's name.
const charmcraftLXDProject = "charmcraft"

// ctlSetupCharmcraftCmd implements "pkgproxyctl setup charmcraft": "setup lxd
// -project charmcraft", so that the LXD build containers of "charmcraft pack"
// download apt packages, snaps and Go modules through pkgproxy, as "setup
// snapcraft" does for snapcraft (docs/design/build-containers.md §16.7).
type ctlSetupCharmcraftCmd struct {
	addr string
	undo bool
}

func (cmd *ctlSetupCharmcraftCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "print how to make charmcraft's LXD builds download through pkgproxy")
}

func (cmd *ctlSetupCharmcraftCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	addAddrFlag(ctx, fl, &cmd.addr)
	addUndoFlag(ctx, fl, &cmd.undo)

	return fl
}

func (cmd *ctlSetupCharmcraftCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printSetupUsage(ctx, fl, l10n.D.Tr(ctx, "Print how to make the LXD build containers of charmcraft download through pkgproxy."))
}

func (cmd *ctlSetupCharmcraftCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	return runCraftSetup(ctx, fl, &cmd.addr, charmcraftLXDProject, cmd.undo)
}

func (cmd *ctlSetupCharmcraftCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}
