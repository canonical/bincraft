// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Command pkgproxy is a multi-call binary, like busybox: which command it
// runs is selected by the base name it was invoked as (see
// docs/design/stats.md), via go-cmdr's router.Cmd with
// UseArgv0 set. One compiled binary, two names on disk — "pkgproxyctl" a
// symlink to "pkgproxy" in every packaging this project ships — so a
// second entry point doesn't pay for its own copy of the Go runtime and
// stdlib.
//
//   - pkgproxy: the daemon (see cmd_pkgproxy.go). Runs a caching proxy for
//     HTTP apt archives, the snap store, and Go modules, sharing one
//     listener (see internal/gateway):
//   - apt: point apt at it as a normal forward proxy, via
//     Acquire::http::Proxy or the http_proxy environment variable.
//   - snap: point snapd at it directly (not tunneled) via the
//     SNAPPY_FORCE_API_URL environment variable — it acts as a
//     reverse relay to the real snap store, caching .snap downloads
//     and assertions. See internal/snapproxy and docs/design/snap.md.
//   - go: point the go command at it via GOPROXY — a reverse-origin
//     proxy chained to an upstream module proxy on a cache miss. See
//     internal/gomodproxy and docs/design/gomod.md §16.
//   - pkgproxyctl: the operator CLI (see ctl.go, cmd_stats.go,
//     cmd_setup*.go), talking to a running daemon's -stats-socket-path.
package main

import (
	"context"
	"os"

	"gitlab.com/zygoon/go-cmdr"
	cmdrl10n "gitlab.com/zygoon/go-cmdr/l10n"
	"gitlab.com/zygoon/go-cmdr/router"
	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// appName is pkgproxy's own name: the router.Cmd key main dispatches the
// daemon under.
const appName = "pkgproxy"

// init registers go-cmdr's own translation catalog alongside pkgproxy's
// (registered by internal/l10n's own init), so a single Translator bound
// in main covers both go-cmdr's built-in strings (usage headers, flag
// default hints, its own error messages) and pkgproxy's.
func init() {
	i18n.Register(cmdrl10n.Domain, cmdrl10n.Catalogs())
}

// ctlName is pkgproxyctl's name: the router.Cmd key main dispatches the
// operator CLI under.
const ctlName = "pkgproxyctl"

// newMainCmd builds the multi-call command tree main runs, dispatching on
// the base name of argv[0]. Commands keep their parsed flags in their own
// fields, so each run needs a fresh tree.
func newMainCmd() *router.Cmd {
	return newMainCmdFor(&pkgproxyCmd{})
}

// newMainCmdFor is newMainCmd with the daemon command given, so a test
// can look at it after a run.
func newMainCmdFor(daemon *pkgproxyCmd) *router.Cmd {
	return &router.Cmd{
		UseArgv0: true,
		Commands: map[string]cmdr.Cmd{
			appName: daemon,
			ctlName: newCtlRouter(),
		},
	}
}

func main() {
	ctx := i18n.WithLocale(context.Background(), i18n.DetectLocale())
	tr := i18n.BindAll(ctx, l10n.D, cmdrl10n.Domain)

	cmdr.RunMain(newMainCmd(), os.Args,
		cmdr.WithBaseContext(ctx),
		cmdr.WithSignals(shutdownSignals...),
		cmdr.WithTranslator(tr))
}
