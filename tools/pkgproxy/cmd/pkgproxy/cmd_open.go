// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
)

// xdgOpenCommand opens a URL in the desktop's browser. Inside a strict
// snap it is the base's /usr/bin/xdg-open, which runs "snapctl user-open"
// and so reaches the desktop portal or snapd's userd through the desktop
// interface (docs/design/setup-page.md §20.5).
const xdgOpenCommand = "xdg-open"

// Retrying /pkgproxy/v1/info: started from the applications menu right after the
// snap is installed, the daemon may not have created its socket yet.
const (
	openStartupWait   = 5 * time.Second
	openRetryInterval = 250 * time.Millisecond
)

// ipv4Any is the IPv4 wildcard address a listener binds to serve every
// interface, which clients cannot connect to.
const ipv4Any = "0.0.0.0"

// snapInstanceNameEnvVar names the snap instance the command runs in, so
// that its advice names "snap start pkgproxy_foo" for a parallel install.
const snapInstanceNameEnvVar = "SNAP_INSTANCE_NAME"

// ctlOpenCmd implements "pkgproxyctl open": ask the running daemon where
// it listens, then open its setup page in the desktop's browser. The snap
// runs it as the pkgproxy.open app, behind the desktop launcher.
type ctlOpenCmd struct {
	socketPath string
}

func (cmd *ctlOpenCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "open the setup page in your browser")
}

func (cmd *ctlOpenCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	fl.StringVar(&cmd.socketPath, flagNameSocketPath, "", l10n.D.Tr(ctx, statsSocketPathUsage))

	return fl
}

func (cmd *ctlOpenCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printUsage(ctx, fl, usageNoArgs(ctx, fl), describe(
		l10n.D.Tr(ctx, "Open the page the running pkgproxy serves at /, with how to set up this machine and others, in your browser. The address is the one pkgproxy listens on, as seen from this machine."),
		l10n.D.Tr(ctx, "The applications menu entry of the pkgproxy snap runs this. If the entry seems to do nothing, run pkgproxy.open in a terminal to see why.")))
}

func (cmd *ctlOpenCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	if cmd.socketPath == "" {
		cmd.socketPath = defaultStatsSocketPath()
	}

	client := &ctlClient{socketPath: cmd.socketPath}
	snapName := os.Getenv(snapInstanceNameEnvVar)

	info, err := waitForInfo(ctx, client.openInfo, openStartupWait)
	if err != nil {
		return l10n.D.Errorf("cannot open the setup page: %w", daemonNotRunning(err))
	}

	if info.SetupPage != nil && !*info.SetupPage {
		if snapName != "" {
			return l10n.D.Errorf("cannot open the setup page: it is turned off. Turn it on with %q", "sudo snap set "+snapName+" setup-page=true")
		}

		return l10n.D.Errorf("cannot open the setup page: it is turned off (%s)", "-setup-page=false")
	}

	url, err := localURL(info.Addr)
	if err != nil {
		return err
	}

	_, stdout, stderr := cmdr.Stdio(ctx)
	_, _ = fmt.Fprintf(stdout, l10n.D.Tr(ctx, "Opening %s in your browser.\n"), url)

	xdgOpen := exec.CommandContext(ctx, xdgOpenCommand, url)
	xdgOpen.Stdout, xdgOpen.Stderr = stdout, stderr

	if err := xdgOpen.Run(); err != nil {
		return l10n.D.Errorf("cannot open %s in a browser: %w. Type that address into your browser yourself", url, err)
	}

	return nil
}

func (cmd *ctlOpenCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// openInfo is the part of statsapi.Info "pkgproxyctl open" needs.
// SetupPage is a pointer so that a daemon older than the field, as
// during a snap refresh, counts as serving the page.
type openInfo struct {
	Addr      string `json:"addr"`
	SetupPage *bool  `json:"setup_page"`
}

// openInfo fetches /pkgproxy/v1/info.
func (c *ctlClient) openInfo(ctx context.Context) (openInfo, error) {
	var info openInfo

	err := c.getJSON(ctx, statsapi.InfoPath, &info)

	return info, err
}

// waitForInfo calls fetch until it succeeds, for up to wait while it
// fails because the daemon's socket is missing or refuses connections,
// as it does while the daemon starts. Any other error is returned at once.
func waitForInfo(ctx context.Context, fetch func(context.Context) (openInfo, error), wait time.Duration) (openInfo, error) {
	deadline := time.Now().Add(wait)

	for {
		info, err := fetch(ctx)
		if err == nil || !isDaemonStarting(err) || !time.Now().Before(deadline) {
			return info, err
		}

		timer := time.NewTimer(min(openRetryInterval, time.Until(deadline)))

		select {
		case <-ctx.Done():
			timer.Stop()

			return info, err
		case <-timer.C:
		}
	}
}

// isDaemonStarting reports whether err is what connecting to the stats
// socket of a daemon that is not up yet fails with.
func isDaemonStarting(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
}

// localURL returns the URL of the setup page on this machine, given the
// daemon's -addr. A wildcard host, which a server listens on but a
// browser cannot connect to, becomes a loopback one: localhost for an
// empty host (Go listens on both IPv4 and IPv6 then), 127.0.0.1 for
// 0.0.0.0 and [::1] for [::]. -public-url plays no part: it is how other
// machines reach pkgproxy, which this one may not be able to.
func localURL(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", l10n.D.Errorf("cannot open the setup page: pkgproxy listens on %q, which is not host:port", addr)
	}

	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return "", l10n.D.Errorf("cannot open the setup page: pkgproxy listens on %q, which has no port number", addr)
	}

	switch host {
	case "":
		host = localhostName
	case ipv4Any:
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}

	return "http://" + net.JoinHostPort(host, port) + setupPagePath, nil
}
