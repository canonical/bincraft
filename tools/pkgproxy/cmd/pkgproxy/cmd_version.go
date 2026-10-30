// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
)

// Environment variables snapd sets for a snap's apps: the snap's version,
// as "snap list" shows it, and its revision.
const (
	snapVersionEnvVar  = "SNAP_VERSION"
	snapRevisionEnvVar = "SNAP_REVISION"
)

// snapVersionLabel labels the snap's line of "pkgproxyctl version".
const snapVersionLabel = "snap"

// ctlBuildVersion returns the version "pkgproxyctl version" reports for
// itself, a variable so that a test, whose binary has no version, can give
// it one.
var ctlBuildVersion = pkgproxyVersion

// ctlVersionCmd implements "pkgproxyctl version": the version of this
// build, of the running daemon (from /pkgproxy/v1/info), and, inside the snap, of
// the snap, so that a user can match the documentation to what runs and
// say what runs in a bug report.
type ctlVersionCmd struct {
	socketPath string
}

func (cmd *ctlVersionCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "show the version of pkgproxyctl and of the running pkgproxy")
}

func (cmd *ctlVersionCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	fl.StringVar(&cmd.socketPath, flagNameSocketPath, "", l10n.D.Tr(ctx, statsSocketPathUsage))

	return fl
}

func (cmd *ctlVersionCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printUsage(ctx, fl, usageNoArgs(ctx, fl), describe(
		l10n.D.Tr(ctx, "Show the version of pkgproxyctl and of the running pkgproxy, and inside the snap the version and revision of the snap. Give them when you report a problem, and read the documentation of the same version."),
		l10n.D.Tr(ctx, "If the running pkgproxy is another build than pkgproxyctl, it says so and how to restart it.")))
}

// versionInfo is the part of statsapi.Info "pkgproxyctl version" needs.
type versionInfo struct {
	Version string `json:"version"`
}

func (cmd *ctlVersionCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	if cmd.socketPath == "" {
		cmd.socketPath = defaultStatsSocketPath()
	}

	_, stdout, stderr := cmdr.Stdio(ctx)
	ours := ctlBuildVersion()
	snapName := os.Getenv(snapInstanceNameEnvVar)

	printVersionLine(stdout, ctlName, ours)

	var info versionInfo

	client := &ctlClient{socketPath: cmd.socketPath}
	err := client.getJSON(ctx, statsapi.InfoPath, &info)

	switch {
	case err != nil && isDaemonStarting(err):
		printVersionLine(stdout, appName, l10n.D.Tr(ctx, "not running"))
	case err != nil:
		printVersionLine(stdout, appName, unknownVersion)
	case info.Version == "":
		printVersionLine(stdout, appName, l10n.D.Tr(ctx, "unknown (from before 0.9.0)"))
	default:
		printVersionLine(stdout, appName, info.Version)
	}

	if snapName != "" {
		printVersionLine(stdout, snapVersionLabel, fmt.Sprintf(l10n.D.Tr(ctx, "%s, revision %s"), os.Getenv(snapVersionEnvVar), os.Getenv(snapRevisionEnvVar)))
	}

	switch {
	case err != nil && isDaemonStarting(err):
		_, _ = fmt.Fprintln(stderr, l10n.D.LocalizedError(ctx, daemonNotRunning(err)))
	case err != nil:
		_, _ = fmt.Fprintln(stderr, l10n.D.LocalizedError(ctx, l10n.D.Errorf("cannot ask pkgproxy for its version: %w", err)))
	case isKnownVersion(info.Version) && isKnownVersion(ours) && info.Version != ours:
		_, _ = fmt.Fprintln(stdout)

		if snapName != "" {
			_, _ = fmt.Fprintf(stdout, l10n.D.Tr(ctx, "The running pkgproxy is another build than this pkgproxyctl. Restart it with %q to run this one.\n"), "sudo snap restart "+snapName)
		} else {
			_, _ = fmt.Fprint(stdout, l10n.D.Tr(ctx, "The running pkgproxy is another build than this pkgproxyctl. Restart your pkgproxy service to run this one.\n"))
		}
	}

	return nil
}

func (cmd *ctlVersionCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// versionLabelWidth lines up the values printVersionLine prints, after the
// longest label, "pkgproxyctl".
const versionLabelWidth = 13

// printVersionLine prints one "<label>  <value>" line of "pkgproxyctl
// version".
func printVersionLine(w io.Writer, label, value string) {
	_, _ = fmt.Fprintf(w, "%-*s%s\n", versionLabelWidth, label, value)
}

// isKnownVersion reports whether v names a build well enough to compare it
// with another: "unknown" and a bare "(devel)" do not.
func isKnownVersion(v string) bool {
	return v != "" && v != unknownVersion && v != develVersion
}
