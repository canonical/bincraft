// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"sort"
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// defaultLxdRemoteURLs is -lxd-remote's baseline, so pkgproxy is useful
// for LXD out of the box with no flags at all — see docs/design/lxd.md
// §17.6/§17.11.
//
// The "pkgproxy-"-prefixed three mirror LXD's own built-in remotes
// (images:, ubuntu:, ubuntu-daily:) for manual `lxc launch
// pkgproxy-ubuntu:...` use. They can't be named "images"/"ubuntu"/
// "ubuntu-daily" outright — verified live against a real `lxc remote
// add images ...`: LXD's client refuses with "Remote images exists as
// <...>" before even looking at the protocol, because those three names
// are permanently registered, unremovable "Static" remotes
// (lxc/config/default.go in github.com/canonical/lxd) — and `lxc remote
// remove images` is refused the same way ("is static and cannot be
// modified"), so there's no way to free up or replace those names on any
// real LXD install. See §17.11.
//
// The "craft-com.ubuntu.cloud-buildd"-named two match
// github.com/canonical/craft-providers's own hardcoded LXD remote names
// (craft_providers/lxd/remotes.py) for the base images snapcraft/
// rockcraft/charmcraft actually build with — neither collides with an
// LXD static remote, and craft-providers' own RemoteImage.add_remote()
// skips creating a remote that's already present under that exact name
// (never checking its address), so pre-registering these two here means
// every craft-provider-driven build transparently uses pkgproxy's cache
// with zero configuration on the tool's side. If pkgproxy is later
// stopped/removed, these entries go stale and must be pointed back at
// the real upstream, as "setup lxd-remote -undo" does
// (craftProvidersLxdRemoteNames), or `lxc remote remove`d for
// craft-providers to create its own — a real, documented caveat (§17.11),
// not a silent trap: craft-providers only fails if the remote exists
// but is actually unreachable, which "pkgproxy is stopped" is.
var defaultLxdRemoteURLs = map[string]string{
	"pkgproxy-images":          "https://images.lxd.canonical.com",
	"pkgproxy-ubuntu":          "https://cloud-images.ubuntu.com/releases",
	"pkgproxy-ubuntu-daily":    "https://cloud-images.ubuntu.com/daily",
	craftBuilddRemoteName:      "https://cloud-images.ubuntu.com/buildd/releases",
	craftBuilddDailyRemoteName: "https://cloud-images.ubuntu.com/buildd/daily",
}

// craftBuilddRemoteName and craftBuilddDailyRemoteName are craft-providers'
// own LXD remote names, among defaultLxdRemoteURLs and
// craftProvidersLxdRemoteNames.
const (
	craftBuilddRemoteName      = "craft-com.ubuntu.cloud-buildd"
	craftBuilddDailyRemoteName = "craft-com.ubuntu.cloud-buildd-daily"
)

// lxdRemoteFlagName is "-lxd-remote"'s flag name, shared by the daemon
// (cmd_pkgproxy.go) and `pkgproxyctl setup lxd-remote`
// (cmd_setup_lxd_remote.go), which both register a flag of this name
// with identical semantics.
const lxdRemoteFlagName = "lxd-remote"

// offSentinel is the "off" sentinel value shared by every LXD-side flag
// that can disable an optional feature via a plain string rather than a
// separate bool flag (-lxd-remote, -lxd-tls-addr) — mirroring "-go-sumdb
// off"'s existing precedent for the same shape.
const offSentinel = "off"

// lxdRemoteFlag is a flag.Value collecting repeated "-lxd-remote
// name=url" occurrences, plus the sentinel "-lxd-remote off" — the same
// string-sentinel shape "-go-sumdb off" already uses in this codebase
// (cmd_pkgproxy.go's cmd.goSumdb) to disable a whole optional side.
type lxdRemoteFlag struct {
	off     bool
	entries []string // "name=url" (set/override) or "name=" (remove), in flag order
}

func (f *lxdRemoteFlag) String() string {
	if f == nil {
		return ""
	}

	if f.off {
		return offSentinel
	}

	return strings.Join(f.entries, ",")
}

func (f *lxdRemoteFlag) Set(v string) error {
	if v == offSentinel {
		f.off = true

		return nil
	}

	if !strings.Contains(v, "=") {
		// The flag package already names the flag and the value.
		return l10n.D.Errorf("expected \"off\" or name=url")
	}

	f.entries = append(f.entries, v)

	return nil
}

// validateRemoteName rejects a remote name that could never be a single,
// unambiguous path segment. Remote names only ever come from operator-
// supplied -lxd-remote flags (never from a client request), so this is a
// config-hygiene check catching a typo early, not the security boundary
// against a malicious client — that's lxdproxy.Handler.ServeHTTP's own
// per-request path validation. See docs/design/lxd.md §17.3.
func validateRemoteName(name string) error {
	if name == "" {
		return l10n.D.Errorf("-lxd-remote: empty remote name")
	}

	if name == "." || name == ".." || strings.Contains(name, "/") {
		return l10n.D.Errorf("-lxd-remote: invalid remote name %q", name)
	}

	return nil
}

// resolveLxdRemotes layers f's entries onto defaultLxdRemoteURLs, in flag
// order: "name=url" sets or overrides that name (whether it started as a
// default or not); "name=" (empty url) removes it. f.off returns
// (nil, nil) — no remotes, no error, meaning the LXD side is disabled
// entirely, distinct from "no remotes configured" only in that off skips
// the defaults too. A pure function of its input so it's unit-testable
// without going through flag.FlagSet parsing.
func resolveLxdRemotes(f lxdRemoteFlag) (map[string]*url.URL, error) {
	if f.off {
		return nil, nil
	}

	raw := make(map[string]string, len(defaultLxdRemoteURLs))
	maps.Copy(raw, defaultLxdRemoteURLs)

	for _, entry := range f.entries {
		name, value, _ := strings.Cut(entry, "=")
		if err := validateRemoteName(name); err != nil {
			return nil, err
		}

		if value == "" {
			delete(raw, name)
			continue
		}

		raw[name] = value
	}

	remotes := make(map[string]*url.URL, len(raw))

	for name, value := range raw {
		u, err := url.Parse(value)
		if err != nil {
			return nil, l10n.D.Errorf("-lxd-remote %s=%s: %w", name, value, err)
		}

		remotes[name] = u
	}

	return remotes, nil
}

// sortedRemoteNames returns remotes' keys sorted, for deterministic
// output wherever multiple remotes are printed or logged.
func sortedRemoteNames(remotes map[string]*url.URL) []string {
	names := make([]string, 0, len(remotes))
	for name := range remotes {
		names = append(names, name)
	}

	sort.Strings(names)

	return names
}

// defaultLxdRemoteNames returns defaultLxdRemoteURLs' keys sorted.
func defaultLxdRemoteNames() []string {
	names := make([]string, 0, len(defaultLxdRemoteURLs))
	for name := range defaultLxdRemoteURLs {
		names = append(names, name)
	}

	sort.Strings(names)

	return names
}

// lxdRemoteFlagUsage is "-lxd-remote"'s help text, shared verbatim by the
// daemon (cmd_pkgproxy.go) and `pkgproxyctl setup lxd-remote`
// (cmd_setup_lxd_remote.go), which register a flag of this name with
// identical semantics. The default names are read from
// defaultLxdRemoteURLs itself rather than hand-copied into the string,
// so this can't go stale the way a literal "images, ubuntu, ubuntu-daily"
// list already did once (those names were renamed — see docs/design/lxd.md
// §17.11 — but the old literal text in this help string wasn't updated
// to match, so "-lxd-remote images=" as the help text itself suggested
// silently no-opped instead of removing the actual default).
func lxdRemoteFlagUsage(ctx context.Context) string {
	return fmt.Sprintf(l10n.D.Tr(ctx, "LXD image server to cache, as name=url; repeatable; name= drops a default; \"off\" caches none (default: %s)"),
		strings.Join(defaultLxdRemoteNames(), ", "))
}
