// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"gitlab.com/zygoon/go-cmdr/flagcmd"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// printUsage renders the help of a leaf command — the daemon and every
// pkgproxyctl command that is not a router — in the one layout they all
// share, the one go-cmdr's router uses for its own help: the usage line
// (already translated and formatted with fl.Name(), naming the
// positional arguments if there are any), then the optional description,
// then "Available options:" and the flags. Every leaf command's
// FlagUsageContext calls it, so flagcmd.MakeCmd uses it as fl.Usage
// (docs/design/cli.md §14.3).
func printUsage(ctx context.Context, fl *flag.FlagSet, line string, desc *guide) {
	w := fl.Output()

	_, _ = fmt.Fprint(w, line, "\n")

	if desc != nil {
		_, _ = desc.WriteTo(w)
	}

	_, _ = fmt.Fprint(w, l10n.D.Tr(ctx, "Available options:")+"\n")

	flagcmd.PrintDefaults(ctx, fl)
}

// usageNoArgs is the usage line of a command without positional
// arguments.
func usageNoArgs(ctx context.Context, fl *flag.FlagSet) string {
	return fmt.Sprintf(l10n.D.Tr(ctx, "Usage: %s [OPTIONS]\n"), fl.Name())
}

// describe returns a guide of the given, already translated, paragraphs:
// the description printUsage prints for most commands.
func describe(paras ...string) *guide {
	g := &guide{}
	for _, p := range paras {
		g.para(p)
	}

	return g
}

// rejectArgs is the check every command without positional arguments
// runs first: stray arguments print the usage and fail, instead of being
// silently ignored.
func rejectArgs(ctx context.Context, fl *flag.FlagSet) error {
	if fl.NArg() == 0 {
		return nil
	}

	quoted := make([]string, 0, fl.NArg())
	for _, arg := range fl.Args() {
		quoted = append(quoted, strconv.QuoteToGraphic(arg))
	}

	fl.Usage()

	return l10n.D.Errorf("cannot run %s: unexpected arguments: %s", fl.Name(), strings.Join(quoted, " "))
}
