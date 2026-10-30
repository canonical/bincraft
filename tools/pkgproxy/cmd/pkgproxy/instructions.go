// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/lxdprovision"
)

// Client config file paths, shared by the startup banner (printSetupInstructions)
// and `pkgproxyctl setup apt`/`setup snap`/`setup lxd` so all of pkgproxy's
// documented setup paths agree with each other.
const (
	aptConfPath   = "/etc/apt/apt.conf.d/99pkgproxy"
	snapdConfDir  = "/etc/systemd/system/snapd.service.d"
	snapdConfPath = snapdConfDir + "/pkgproxy.conf"
)

// msgThenRun introduces the commands that follow a configuration change in
// several guides.
const msgThenRun = "then run:"

// aptProxyConf returns the apt configuration line that points apt at the
// pkgproxy reachable at base.
func aptProxyConf(base string) string {
	return fmt.Sprintf(`Acquire::http::Proxy "%s";`, base)
}

// aptNoRetryDelayConf is the apt configuration line that makes apt retry a
// failed download at once instead of after a delay (see
// lxdprovision.AptNoRetryDelayConf), and aptRetryDelayFixedIn the first
// apt that does not need it.
const (
	aptNoRetryDelayConf  = lxdprovision.AptNoRetryDelayConf
	aptRetryDelayFixedIn = "3.1.3"
)

// aptOldAptAdvice says what a client with an apt older than
// aptRetryDelayFixedIn also needs.
func aptOldAptAdvice(ctx context.Context) string {
	return fmt.Sprintf(l10n.D.Tr(ctx, "If the client's apt is older than %s, also add %s. Without it, apt update can hang while pkgproxy is offline."), aptRetryDelayFixedIn, aptNoRetryDelayConf)
}

// aptOldAptCond is the POSIX sh condition that holds when the apt on the
// machine running it is older than aptRetryDelayFixedIn.
const aptOldAptCond = `dpkg --compare-versions "$(dpkg-query -W -f='${Version}' apt)" lt ` + aptRetryDelayFixedIn

// snapdDropIn returns the lines of the systemd drop-in (snapdConfPath)
// that points snapd at the pkgproxy reachable at base.
func snapdDropIn(base string) []string {
	return []string{"[Service]", "Environment=SNAPPY_FORCE_API_URL=" + base}
}

// systemctlDaemonReloadCmd and systemctlRestartSnapdCmd make snapd pick up
// a change to snapdConfPath.
const (
	systemctlDaemonReloadCmd = "systemctl daemon-reload"
	systemctlRestartSnapdCmd = "systemctl restart snapd"
)

// goProxyValue returns the GOPROXY value for the go module proxy at goURL:
// pkgproxy first, then direct for whatever it cannot serve.
func goProxyValue(goURL string) string {
	return goURL + ",direct"
}

// shellFail returns a POSIX sh compound command that prints msg to stderr
// and exits 1. msg is quoted, so a translated message is safe to embed.
func shellFail(msg string) string {
	return "{ echo " + shellQuote(msg) + " >&2; exit 1; }"
}

// localhostName is shared by proxyHost's no-hostname fallback and
// lxdtls.go's generated certificate's DNS-name SAN list.
const localhostName = "localhost"

// proxyBaseURL returns the base URL clients should be pointed at, given
// the -addr this server is listening on. addr's host is normally a
// wildcard or empty (the default, ":3142", binds all interfaces) — not
// itself a usable client-facing address — so it's replaced with this
// machine's hostname: a reasonable, copy-paste-usable default for the
// common case (clients on the same LAN, DNS/mDNS resolves the hostname),
// though not guaranteed correct for every network topology. An explicit
// host in addr (the operator bound a specific interface/IP on purpose)
// is used as-is.
func proxyBaseURL(addr string) string {
	host := urlHost(proxyHost(addr))

	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		port = ""
	}

	if port == "" {
		return "http://" + host
	}

	return fmt.Sprintf("http://%s:%s", host, port)
}

// urlHost returns host in the form a URL's authority needs: an IPv6
// address gets the square brackets net.SplitHostPort stripped from it,
// so "[::1]:3142" becomes "http://[::1]:3142" rather than the unparsable
// "http://::1:3142". A host that is already bracketed (from an addr with
// no port, which net.SplitHostPort rejects) is left alone.
func urlHost(host string) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}

	return host
}

// proxyHost returns the bare host (no scheme, no port) clients should point
// at, given the -addr this server is listening on — the same host
// substitution proxyBaseURL applies, without the scheme/port it adds on
// top, for callers that append a port of their own: appending one to a
// full proxyBaseURL result would double up the port already embedded in
// it.
func proxyHost(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}

	if host == "" || host == ipv4Any || host == "::" {
		if h, err := os.Hostname(); err == nil {
			return h
		}

		return localhostName
	}

	return host
}

// goProxyURL returns the GOPROXY URL clients should be pointed at, given
// the -addr this server is listening on and the -go-base-path it serves
// the go module proxy under.
func goProxyURL(addr, goBasePath string) string {
	return proxyBaseURL(addr) + goBasePath
}

// lxdRemoteBaseURL returns the base URL `lxc remote add` commands should
// target for pkgproxy's LXD side: HTTPS, on the port -lxd-tls-addr
// binds. Unlike every other side (plain HTTP via proxyBaseURL), this
// must be HTTPS — verified live against a real `lxc remote add`, which
// refuses a plain http:// URL client-side with no override flag, before
// any network call even happens (see lxdtls.go's package doc comment
// and docs/design/lxd.md §17.10). ok is false when tlsAddr == offSentinel
// (the operator disabled pkgproxy's own TLS listener): there is then no
// URL that will actually work for a real lxc client, so callers must not
// print `lxc remote add` commands at all in that case — see
// lxdRemoteInstructionLines.
func lxdRemoteBaseURL(addr, tlsAddr string) (base string, ok bool) {
	if tlsAddr == offSentinel {
		return "", false
	}

	return "https://" + urlHost(proxyHost(addr)) + addrPort(tlsAddr), true
}

// lxdRemoteRootGuardScript returns the first line of every printed LXD-remote
// setup/undo script: it refuses to run under sudo (root with $SUDO_USER
// set), before lxdConfDirDetectScript's $HOME-based lookup ever runs. A
// genuine root login (no $SUDO_USER, e.g. a root-only VM or CI guest) is
// allowed: there $HOME is root's own and root is the user of lxc.
//
// Unlike "setup apt", "setup snap" and "setup docker", which write into
// root-owned system paths and genuinely need sudo ("setup go", "setup
// lxd" and "setup snapcraft" need no root either), "setup lxd-remote"
// only ever touches the invoking user's
// own per-user lxc client config ($HOME/.config/lxc or the snap
// client's equivalent — see lxdConfDirDetectScript) — a `lxc remote
// add`/`remote remove` and a cert drop under $LXC_CONF_DIR/servercerts,
// nothing system-wide. Piped to `sudo sh` out of the same habit those
// three require, `sudo` resets $HOME to /root by default, so
// the script "succeeds" with no error but silently configures root's
// own lxc client instead of the operator's — meaning `lxc`/`snapcraft`,
// run as the operator's own user, never see the registered remotes at
// all. Reproduced live (gitlab.com/zygoon/pkgproxy#25): exactly this
// happened on a real machine — `setup lxd-remote | sudo sh` reported no
// error, but a subsequent unprivileged `lxc remote list` and `snapcraft
// pack` still showed only craft-providers' own remote pointing at the
// real upstream, never pkgproxy's.
func lxdRemoteRootGuardScript(ctx context.Context) string {
	return `[ "$(id -u)" = 0 ] && [ -n "${SUDO_USER:-}" ] && ` + shellFail("pkgproxyctl setup lxd-remote: "+l10n.D.Tr(ctx, "run this as the user who runs lxc, not with sudo: it changes that user's own lxc configuration"))
}

// lxdConfDirInitScript makes the snap-packaged lxc create its per-user
// config on a fresh install, which it only does on its own first
// invocation: without it lxdConfDirDetectScript sees neither config.yml
// and picks $HOME/.config/lxc, a directory the snap client never reads.
// Failure (no lxc yet, daemon not ready) is fine: the script's own lxc
// calls report it.
const lxdConfDirInitScript = `lxc list >/dev/null 2>&1 || true`

// lxdConfDirDetectScript sets $LXC_CONF_DIR to wherever this client's lxc
// actually keeps its config — verified live against a real lxc, this is
// $HOME/.config/lxc normally, but $HOME/snap/lxd/common/config for the
// snap-packaged client (lxc/main.go's PreRun resolves $LXD_CONF, or
// $HOME/.config/lxc — the snap's wrapper redirects $HOME/$LXD_CONF
// itself before the real binary ever runs, which a plain shell
// script has no way to observe directly, so this detects by checking
// which config.yml already exists instead). A fresh, never-configured
// lxc has neither file yet; $HOME/.config/lxc is used as the sourceless
// default in that case, matching lxc's own fallback.
const lxdConfDirDetectScript = `LXC_CONF_DIR="$HOME/.config/lxc"; [ -f "$HOME/snap/lxd/common/config/config.yml" ] && LXC_CONF_DIR="$HOME/snap/lxd/common/config"`

// lxdCertDownloadURL returns the URL a setup script curls to fetch
// pkgproxy's LXD TLS certificate — see lxdCertDownloadPath's doc
// comment for why this must be the plain-HTTP base, never the HTTPS one.
func lxdCertDownloadURL(addr string) string {
	return proxyBaseURL(addr) + lxdCertDownloadPath
}

// lxdRemoteURL returns the URL an lxc client should use to reach
// pkgproxy's cached copy of the named remote.
func lxdRemoteURL(base, lxdBasePath, name string) string {
	return fmt.Sprintf("%s%s/%s", base, lxdBasePath, name)
}

// shellQuote wraps s in single quotes for safe embedding in a generated
// POSIX sh command, escaping any single quote in s itself via the
// standard '\”-close-escaped-quote-reopen trick. Every string this is
// actually used on (a pkgproxy-constructed URL, or an upstream URL an
// operator supplied via -lxd-remote) is vanishingly unlikely to contain
// one, but quoting correctly regardless costs nothing.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// lxdRemoteInstructionLines returns the full shell script (one line per
// step, valid POSIX sh, safe to pipe to `sh`) that makes every remote in
// remotes (name -> real upstream URL, exactly what resolveLxdRemotes
// returns) point at pkgproxy's cache and pins pkgproxy's certificate for
// it — the exact recipe verified live end to end (`lxc image list` and a
// real `lxc launch`, both succeeding) against a real lxc/LXD daemon; see
// lxdtls.go's package doc comment for why a plain `lxc remote add
// --accept-certificate` alone does not work. undo reverses it with
// lxdRemoteUndoLines.
//
// Apply actively *converges* rather than defensively skips: a
// same-named remote that already exists — pointing anywhere, including a
// completely different tool's own registration (craft-providers does
// exactly this for the two "craft-com.ubuntu.cloud-buildd*" default
// names, confirmed live on a real machine that had already run
// snapcraft — see docs/design/lxd.md §17.11) — is removed and re-added
// rather than left alone, since a remote a caching feature isn't
// allowed to touch never benefits from that caching. This is safe
// because pkgproxy always has the real upstream URL in hand, so undo
// can point such a remote back. A remote already pointing at pkgproxy
// is left alone, so a repeat run tears nothing down.
func lxdRemoteInstructionLines(ctx context.Context, lxdBase, lxdBasePath, certURL string, remotes map[string]*url.URL, undo bool) []string {
	if len(remotes) == 0 {
		return nil
	}

	names := sortedRemoteNames(remotes)
	lines := []string{lxdRemoteRootGuardScript(ctx), lxdConfDirInitScript, lxdConfDirDetectScript}

	if undo {
		return append(lines, lxdRemoteUndoLines(lxdBasePath, names, remotes)...)
	}

	lines = append(lines, `mkdir -p "$LXC_CONF_DIR/servercerts"`)

	for _, name := range names {
		targetURL := lxdRemoteURL(lxdBase, lxdBasePath, name)

		lines = append(lines,
			lxdRemoteExistingLine(name),
			fmt.Sprintf(`[ -n "$EXISTING" ] && [ "$EXISTING" != %s ] && lxc remote remove %s && EXISTING=""`, shellQuote(targetURL), name),
			fmt.Sprintf(`[ -z "$EXISTING" ] && lxc remote add %s %s --protocol=simplestreams`, name, shellQuote(targetURL)),
			fmt.Sprintf(`curl -fsS %s -o "$LXC_CONF_DIR/servercerts/%s.crt"`, certURL, name),
		)
	}

	return lines
}

// lxdRemoteExistingLine returns the script line that sets $EXISTING to
// the URL of the remote called name, or to nothing when there is none.
func lxdRemoteExistingLine(name string) string {
	return fmt.Sprintf(`EXISTING=$(lxc remote list --format csv 2>/dev/null | awk -F, -v n=%s '$1==n{print $2; exit}')`, shellQuote(name))
}

// craftProvidersLxdRemoteNames are the remotes among
// defaultLxdRemoteURLs that craft-providers adds on its own, pointing at
// the real upstream, when they are missing (see defaultLxdRemoteURLs).
var craftProvidersLxdRemoteNames = map[string]bool{
	craftBuilddRemoteName:      true,
	craftBuilddDailyRemoteName: true,
}

// lxdRemoteUndoLines returns the undo script's lines for the remotes
// called names. Undo touches only a remote that points at pkgproxy: its
// URL is https, on any host and port, with the path pkgproxy serves that
// remote at (lxdRemoteURL), so a remote set up while pkgproxy listened
// elsewhere is still found. Such a remote is removed, with the
// certificate setup pinned for it, except one of
// craftProvidersLxdRemoteNames, which is pointed back at its real
// upstream, as craft-providers would add it. A remote that does not
// exist, or points elsewhere, is left alone, so undoing before setting
// up, or twice, changes nothing.
func lxdRemoteUndoLines(lxdBasePath string, names []string, remotes map[string]*url.URL) []string {
	lines := make([]string, 0, 2*len(names))

	for _, name := range names {
		act := fmt.Sprintf(`lxc remote remove %s && rm -f "$LXC_CONF_DIR/servercerts/%s.crt"`, name, name)
		if craftProvidersLxdRemoteNames[name] {
			act += fmt.Sprintf(` && lxc remote add %s %s --protocol=simplestreams`, name, shellQuote(remotes[name].String()))
		}

		lines = append(lines,
			lxdRemoteExistingLine(name),
			fmt.Sprintf(`case "$EXISTING" in https://*%s) %s ;; esac`, shellQuote(lxdBasePath+"/"+name), act),
		)
	}

	return lines
}

// printSetupInstructions writes copy-paste-ready client setup snippets
// for apt, snap, go modules, and (when at least one remote is configured)
// LXD to w, once, at startup — separate from the slog-based logging
// (which goes to stderr) so redirecting logs doesn't also hide these.
// lxdRemotes is nil/empty when the LXD side is disabled (-lxd-remote
// off), in which case its section is omitted entirely rather than
// printed with nothing to show — unlike apt/snap/go, which are always on.
// docker adds a pointer to "pkgproxyctl setup docker" when the Docker Hub
// mirror is on: its setup edits daemon.json, too much for a snippet here.
func printSetupInstructions(ctx context.Context, w io.Writer, addr, goBasePath, lxdBasePath, lxdTLSAddr string, lxdRemotes map[string]*url.URL, docker bool) {
	_, _ = fmt.Fprintln(w)
	_, _ = setupBannerGuide(ctx, addr, goBasePath, lxdBasePath, lxdTLSAddr, lxdRemotes, docker).WriteTo(w)
}

// setupBannerGuide returns the guide printSetupInstructions prints.
func setupBannerGuide(ctx context.Context, addr, goBasePath, lxdBasePath, lxdTLSAddr string, lxdRemotes map[string]*url.URL, docker bool) *guide {
	base := proxyBaseURL(addr)
	g := &guide{}

	g.para(fmt.Sprintf(l10n.D.Tr(ctx, "pkgproxy is listening on %s"), base))

	g.section()
	g.para(fmt.Sprintf(l10n.D.Tr(ctx, "To cache apt packages, add this to %s on each client machine:"), aptConfPath))
	g.code(aptProxyConf(base))
	g.para(aptOldAptAdvice(ctx))

	g.section()
	g.para(fmt.Sprintf(l10n.D.Tr(ctx, "To cache snap packages and assertions, on each client machine create %s with:"), snapdConfPath))
	g.code(snapdDropIn(base)...)
	g.para(l10n.D.Tr(ctx, msgThenRun))
	g.code("sudo "+systemctlDaemonReloadCmd, "sudo "+systemctlRestartSnapdCmd)

	g.section()
	g.para(l10n.D.Tr(ctx, "To cache Go modules, set GOPROXY on each client machine:"))
	g.code("go env -w GOPROXY=" + goProxyValue(goProxyURL(addr, goBasePath)))
	g.para(l10n.D.Tr(ctx, "or set it only in the environment of one shell or CI job."))

	if docker {
		g.section()
		g.para(l10n.D.Tr(ctx, "To cache Docker Hub images, see \"pkgproxyctl setup docker\"."))
	}

	if len(lxdRemotes) == 0 {
		return g
	}

	g.section()

	lxdBase, ok := lxdRemoteBaseURL(addr, lxdTLSAddr)
	if !ok {
		g.para(l10n.D.Tr(ctx, "LXD image servers are configured, but -lxd-tls-addr is \"off\", and lxc only accepts image servers over HTTPS. Turn -lxd-tls-addr on, or put your own HTTPS proxy in front of pkgproxy's -lxd-base-path."))

		return g
	}

	g.para(l10n.D.Tr(ctx, "To cache LXD images, run this on each client machine as the user who runs lxc. It adds pkgproxy as an image server and trusts its self-signed certificate:"))
	g.code(lxdRemoteInstructionLines(ctx, lxdBase, lxdBasePath, lxdCertDownloadURL(addr), lxdRemotes, false)...)

	return g
}
