// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/router"
)

// statsSubcommandName is "pkgproxyctl stats"'s name, both as the
// router.Cmd map key and its Order entry.
const statsSubcommandName = "stats"

// setupSubcommandName is "pkgproxyctl setup"'s name — a subcommand that
// groups client-specific configuration subcommands (apt, snap, lxd) so the
// CLI reads naturally: `pkgproxyctl setup apt`, `pkgproxyctl setup snap`, etc.
const setupSubcommandName = "setup"

// cacheSubcommandName is "pkgproxyctl cache"'s name — a subcommand that
// groups cache-management subcommands (currently just "invalidate").
const cacheSubcommandName = "cache"

// offlineSubcommandName is "pkgproxyctl offline"'s name — a subcommand
// that reads and flips the daemon's offline mode.
const offlineSubcommandName = "offline"

// openSubcommandName is "pkgproxyctl open"'s name — the command behind
// the snap's desktop launcher, opening the setup page in a browser.
const openSubcommandName = "open"

// versionSubcommandName is "pkgproxyctl version"'s name — a subcommand that
// shows the version of pkgproxyctl and of the running daemon.
const versionSubcommandName = "version"

// newCtlRouter builds pkgproxyctl's command tree — "stats", "setup",
// "cache", "offline", "open", and "version" — a router (rather than a single flat command)
// leaves room for later subcommands without a breaking CLI restructure.
// "stats" lives in cmd_stats.go, "setup" and its own children in
// cmd_setup.go/cmd_setup_*.go, "cache" and its own children in
// cmd_cache.go, "offline" in cmd_offline.go, "open" in cmd_open.go,
// "version" in cmd_version.go — this file is package
// wiring, not a command of its own.
func newCtlRouter() *router.Cmd {
	return &router.Cmd{
		Commands: map[string]cmdr.Cmd{
			statsSubcommandName:   &ctlStatsCmd{},
			setupSubcommandName:   newCtlSetupCmd(),
			cacheSubcommandName:   newCtlCacheCmd(),
			offlineSubcommandName: newCtlOfflineCmd(),
			openSubcommandName:    &ctlOpenCmd{},
			versionSubcommandName: &ctlVersionCmd{},
		},
		Order: []string{statsSubcommandName, setupSubcommandName, cacheSubcommandName, offlineSubcommandName, openSubcommandName, versionSubcommandName},
	}
}
