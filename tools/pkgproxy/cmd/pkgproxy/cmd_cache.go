// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"
	"gitlab.com/zygoon/go-cmdr/router"

	"gitlab.com/zygoon/pkgproxy/internal/adminapi"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// cacheInvalidateSubcommandName is "pkgproxyctl cache invalidate"'s name,
// both as the router.Cmd map key and its Order entry — the only child of
// "cache" for now, but a router (rather than a flat command) leaves room
// for a later sibling (e.g. a broader purge) without a breaking CLI
// restructure, mirroring newCtlSetupCmd's rationale in cmd_setup.go.
const cacheInvalidateSubcommandName = "invalidate"

// ctlCacheCmd implements "pkgproxyctl cache", dispatching to cache
// management subcommands. It wraps a router.Cmd rather than registering
// that router directly so it can supply a OneLiner — see ctlSetupCmd's
// doc comment in cmd_setup.go for why.
type ctlCacheCmd struct {
	router *router.Cmd
}

func newCtlCacheCmd() *ctlCacheCmd {
	return &ctlCacheCmd{router: &router.Cmd{
		Commands: map[string]cmdr.Cmd{
			cacheInvalidateSubcommandName: &ctlCacheInvalidateCmd{},
		},
		Order: []string{cacheInvalidateSubcommandName},
	}}
}

func (cmd *ctlCacheCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "manage the cache")
}

func (cmd *ctlCacheCmd) Run(ctx context.Context, args []string) error {
	return cmd.router.Run(ctx, args)
}

// ctlCacheInvalidateCmd implements "pkgproxyctl cache invalidate <url>":
// evict one cached apt object (a dists/**/Release/InRelease/Packages*/
// Sources*, or pool/** file) named by the exact URL a client would fetch
// it at through the proxy. This is the operator escape hatch for a stale
// entry that needs to go now rather than waiting on -revalidate-ttl or a
// mirror's own Last-Modified to catch up — see internal/adminapi's
// DELETE /pkgproxy/v1/cache.
type ctlCacheInvalidateCmd struct {
	socketPath string
}

func (cmd *ctlCacheInvalidateCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "throw away the cached copy of one apt file")
}

func (cmd *ctlCacheInvalidateCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	return adminFlagSet(ctx, &cmd.socketPath)
}

// adminFlagSet is the flag set of the commands that talk to the admin
// socket: just -socket-path, which it stores in socketPath.
func adminFlagSet(ctx context.Context, socketPath *string) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	fl.StringVar(socketPath, flagNameSocketPath, "", l10n.D.Tr(ctx, "pkgproxy's admin socket (default: $SNAP_COMMON/admin.sock in the snap, otherwise /run/pkgproxy/admin.sock)"))

	return fl
}

// FlagUsageContext names the URL argument and says what it may be: only
// apt's objects can be invalidated (internal/adminapi resolves the URL
// with apt's cachekey.PathResolver), so the help says what the other
// kinds of download do instead.
func (cmd *ctlCacheInvalidateCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	g := &guide{}
	g.para(l10n.D.Tr(ctx, "Throw away pkgproxy's copy of one apt file, so that the next request for it downloads it again. URL is the http:// address apt downloads the file from, with dists/ or pool/ in its path, for example:"))
	g.code("http://deb.debian.org/debian/dists/bookworm/InRelease")
	g.para(l10n.D.Tr(ctx, "Only apt files can be thrown away one by one. Snaps, Go modules, LXD images and Docker images are checked against their hashes as they download, and their lists are checked again after a few minutes."))

	printUsage(ctx, fl, fmt.Sprintf(l10n.D.Tr(ctx, "Usage: %s [OPTIONS] URL\n"), fl.Name()), g)
}

func (cmd *ctlCacheInvalidateCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	args := fl.Args()
	if len(args) != 1 {
		fl.Usage()

		return l10n.D.Errorf("cannot invalidate a cache entry: expected one URL argument, got %d", len(args))
	}

	if cmd.socketPath == "" {
		cmd.socketPath = defaultAdminSocketPath()
	}

	client := &ctlClient{socketPath: cmd.socketPath}

	if err := client.doJSON(ctx, http.MethodDelete, adminapi.CachePath, map[string]string{"url": args[0]}, nil); err != nil {
		return err
	}

	_, stdout, _ := cmdr.Stdio(ctx)
	_, _ = fmt.Fprintf(stdout, l10n.D.Tr(ctx, "invalidated cache entry for %s\n"), args[0])

	return nil
}

func (cmd *ctlCacheInvalidateCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// doJSON issues an HTTP request with method for path against the admin
// socket c targets, JSON-encoding in as the body unless it is nil and
// decoding the response into out unless that is nil — same UNIX-socket
// transport as getJSON, just a different verb and body. A non-200 answer
// is an error carrying whatever the daemon said, so a rejected request
// says why.
func (c *ctlClient) doJSON(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader

	if in != nil {
		var buf bytes.Buffer
		if err := json.NewEncoder(&buf).Encode(in); err != nil {
			return err
		}

		body = &buf
	}

	req, err := http.NewRequestWithContext(ctx, method, "http://pkgproxy-admin"+path, body)
	if err != nil {
		return err
	}

	if in != nil {
		req.Header.Set(httpheader.ContentType, httpheader.JSON)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return l10n.D.Errorf("cannot reach pkgproxy's admin socket (%s): %w", c.socketPath, err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))

		if reason := strings.TrimSpace(string(msg)); reason != "" {
			return l10n.D.Errorf("cannot use pkgproxy's admin socket: %s answered HTTP %d: %s", path, resp.StatusCode, reason)
		}

		return l10n.D.Errorf("cannot use pkgproxy's admin socket: %s answered HTTP %d", path, resp.StatusCode)
	}

	if out == nil {
		return nil
	}

	return json.NewDecoder(resp.Body).Decode(out)
}
