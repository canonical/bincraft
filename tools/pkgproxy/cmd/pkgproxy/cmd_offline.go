// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"text/tabwriter"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"
	"gitlab.com/zygoon/go-cmdr/router"

	"gitlab.com/zygoon/pkgproxy/internal/adminapi"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

// Names of the children of "pkgproxyctl offline".
const (
	offlineStatusSubcommandName = "status"
	offlineOnSubcommandName     = "on"
	offlineOffSubcommandName    = "off"
	offlineModeSubcommandName   = "mode"
)

// ctlOfflineCmd implements "pkgproxyctl offline", dispatching to the
// status, on, off and mode subcommands; without one it reports the
// status, as the router's Implicit command, so its help says the command
// is optional. It wraps a router.Cmd for the reason ctlCacheCmd does.
type ctlOfflineCmd struct {
	router *router.Cmd
}

func newCtlOfflineCmd() *ctlOfflineCmd {
	status := &ctlOfflineActionCmd{action: offlineActionStatus}

	return &ctlOfflineCmd{router: &router.Cmd{
		Implicit: status,
		Commands: map[string]cmdr.Cmd{
			offlineStatusSubcommandName: status,
			offlineOnSubcommandName:     &ctlOfflineActionCmd{action: offlineActionOn},
			offlineOffSubcommandName:    &ctlOfflineActionCmd{action: offlineActionOff},
			offlineModeSubcommandName:   &ctlOfflineActionCmd{action: offlineActionMode},
		},
		Order: []string{offlineStatusSubcommandName, offlineOnSubcommandName, offlineOffSubcommandName, offlineModeSubcommandName},
	}}
}

func (cmd *ctlOfflineCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "show or change the offline mode")
}

func (cmd *ctlOfflineCmd) Run(ctx context.Context, args []string) error {
	return cmd.router.Run(ctx, args)
}

// offlineAction is what one "pkgproxyctl offline" subcommand asks of the
// daemon.
type offlineAction int

const (
	offlineActionStatus offlineAction = iota // report the mode
	offlineActionOn                          // set the mode offline
	offlineActionOff                         // set the mode never
	offlineActionMode                        // set the mode given as the argument
)

// ctlOfflineActionCmd implements "pkgproxyctl offline status|on|off|mode":
// ask the daemon's admin socket for the offline state, or first set it.
// Either way it prints the state the daemon answers with, so a switch that
// did not take is visible.
type ctlOfflineActionCmd struct {
	socketPath    string
	action        offlineAction
	keepAutomatic bool
}

func (cmd *ctlOfflineActionCmd) OneLinerContext(ctx context.Context) string {
	switch cmd.action {
	case offlineActionMode:
		return l10n.D.Tr(ctx, "set the offline mode: \"never\", \"store-overloaded\" or \"offline\"")
	case offlineActionStatus:
		return l10n.D.Tr(ctx, "show the offline mode and the upstreams left alone for now")
	case offlineActionOn:
		return l10n.D.Tr(ctx, "serve only from the cache, the mode \"offline\"")
	default:
		return l10n.D.Tr(ctx, "go back to the mode \"never\": contact upstreams as needed")
	}
}

func (cmd *ctlOfflineActionCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := adminFlagSet(ctx, &cmd.socketPath)

	if cmd.action == offlineActionMode {
		fl.BoolVar(&cmd.keepAutomatic, "keep-automatic", false, l10n.D.Tr(ctx, "set the mode that applies once this machine is online again, and stay offline while it is not (-auto-offline); the snap's configure hook uses it"))
	}

	return fl
}

// FlagUsageContext names mode's MODE argument and lists the modes; the
// other actions take no arguments.
func (cmd *ctlOfflineActionCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	switch cmd.action {
	case offlineActionMode:
		var (
			buf bytes.Buffer
			tw  = tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
		)

		for _, m := range []struct {
			mode offline.Mode
			desc string
		}{
			{offline.ModeNever, l10n.D.Tr(ctx, "contact upstreams as needed")},
			{offline.ModeStoreOverloaded, l10n.D.Tr(ctx, "serve from the cache while an upstream is in trouble")},
			{offline.ModeOffline, l10n.D.Tr(ctx, "serve only from the cache and contact no upstream")},
		} {
			_, _ = fmt.Fprintf(tw, "%s\t%s\n", m.mode, m.desc)
		}

		_ = tw.Flush()

		g := &guide{}
		g.para(l10n.D.Tr(ctx, "Set how pkgproxy uses its upstreams. MODE is one of:"))
		g.code(strings.TrimSuffix(buf.String(), "\n"))

		printUsage(ctx, fl, fmt.Sprintf(l10n.D.Tr(ctx, "Usage: %s [OPTIONS] MODE\n"), fl.Name()), g)
	case offlineActionStatus:
		printUsage(ctx, fl, usageNoArgs(ctx, fl), describe(l10n.D.Tr(ctx, "Show the offline mode, and each upstream pkgproxy is leaving alone for now. This is what pkgproxyctl offline does without a command.")))
	case offlineActionOn:
		printUsage(ctx, fl, usageNoArgs(ctx, fl), describe(l10n.D.Tr(ctx, "Make pkgproxy serve only from its cache and contact no upstream, the same as the mode \"offline\".")))
	default:
		printUsage(ctx, fl, usageNoArgs(ctx, fl), describe(l10n.D.Tr(ctx, "Make pkgproxy contact upstreams as needed again, the same as the mode \"never\".")))
	}
}

func (cmd *ctlOfflineActionCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	mode := offline.ModeNever
	if cmd.action == offlineActionOn {
		mode = offline.ModeOffline
	}

	if cmd.action == offlineActionMode {
		if fl.NArg() != 1 {
			fl.Usage()

			return l10n.D.Errorf("cannot set the offline mode: expected one MODE argument, got %d", fl.NArg())
		}

		var err error
		if mode, err = offline.ParseMode(fl.Arg(0)); err != nil {
			return err
		}
	} else if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	if cmd.socketPath == "" {
		cmd.socketPath = defaultAdminSocketPath()
	}

	client := &ctlClient{socketPath: cmd.socketPath}

	var state adminapi.OfflineState

	var err error
	if cmd.action != offlineActionStatus {
		err = client.doJSON(ctx, http.MethodPut, adminapi.OfflinePath, adminapi.OfflineState{Mode: mode.String(), KeepAutomatic: cmd.keepAutomatic}, &state)
	} else {
		err = client.doJSON(ctx, http.MethodGet, adminapi.OfflinePath, nil, &state)
	}

	if err != nil {
		return err
	}

	_, stdout, _ := cmdr.Stdio(ctx)

	printOfflineState(ctx, stdout, state.Mode, state.Upstreams)

	printOfflineAutomatic(ctx, stdout, state.Automatic, state.ConfiguredMode)

	return reportOfflineRestart(ctx, stdout, &state)
}

// printOfflineState writes the offline mode, and a line for each upstream
// a breaker is not closed for, as "pkgproxyctl offline status" and
// "pkgproxyctl stats" show them.
func printOfflineState(ctx context.Context, w io.Writer, mode string, upstreams []offline.UpstreamState) {
	_, _ = fmt.Fprintf(w, l10n.D.Tr(ctx, "offline mode: %q\n"), mode)

	for _, u := range upstreams {
		if u.RetryInSeconds > 0 {
			_, _ = fmt.Fprintf(w, l10n.D.Tr(ctx, "upstream %s: %s, next probe in %d s\n"), u.Host, u.State, u.RetryInSeconds)
		} else {
			_, _ = fmt.Fprintf(w, l10n.D.Tr(ctx, "upstream %s: %s\n"), u.Host, u.State)
		}
	}
}

// printOfflineAutomatic says why the daemon is offline when it went
// offline by itself (-auto-offline), and configured, the mode that applies
// once that ends, as "pkgproxyctl offline status" and "pkgproxyctl stats"
// show it.
func printOfflineAutomatic(ctx context.Context, w io.Writer, automatic, configured string) {
	switch automatic {
	case "":
	case offline.AutomaticAirplaneMode:
		_, _ = fmt.Fprintf(w, l10n.D.Tr(ctx, "offline automatically, because of airplane mode; the mode %q applies again when it ends\n"), configured)
	default:
		_, _ = fmt.Fprintf(w, l10n.D.Tr(ctx, "offline automatically, because this machine has no network; the mode %q applies again when it is back\n"), configured)
	}
}

// reportOfflineRestart says what becomes of the mode when the daemon
// restarts, if that is not the mode it is in now: outside the snap a mode
// set at run time lasts until a restart, and in the snap it does too when
// it could not be kept as the offline-mode snap option. A daemon too old
// to report its restart mode gets no comment.
func reportOfflineRestart(ctx context.Context, stdout io.Writer, state *adminapi.OfflineState) error {
	// While offline automatically, what a restart keeps or loses is the
	// configured mode: the restarted daemon goes offline again by itself.
	current := state.Mode
	if state.Automatic != "" {
		current = state.ConfiguredMode
	}

	if state.PersistError != "" {
		return l10n.D.Errorf("cannot persist the offline mode %q: %s; pkgproxy goes back to the mode %q when it restarts", current, state.PersistError, state.RestartMode)
	}

	if state.RestartMode == "" || state.RestartMode == current {
		return nil
	}

	if state.Persistent {
		_, _ = fmt.Fprintf(stdout, l10n.D.Tr(ctx, "this lasts until pkgproxy restarts, which goes back to the mode %q: the mode could not be kept as the snap option \"offline-mode\"\n"), state.RestartMode)
	} else {
		_, _ = fmt.Fprintf(stdout, l10n.D.Tr(ctx, "this lasts until pkgproxy restarts, which goes back to the mode %q; start pkgproxy with \"-offline-mode %s\" to keep it\n"), state.RestartMode, current)
	}

	return nil
}

func (cmd *ctlOfflineActionCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}
