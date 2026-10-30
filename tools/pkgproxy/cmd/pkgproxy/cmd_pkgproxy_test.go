// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/zygoon/go-cmdr/cmdtest"

	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

// TestNewLxdTLSServer_SocketPath_ListensUnix reproduces the shape a
// bundling consumer like image-garden needs (gitlab.com/zygoon/
// pkgproxy#18): with -lxd-tls-socket-path set, the LXD HTTPS listener
// binds a UNIX socket at that path instead of TCP on -lxd-tls-addr, so
// it can be bridged into a QEMU guest (or anywhere else) without ever
// binding a host TCP port.
func TestNewLxdTLSServer_SocketPath_ListensUnix(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "lxd-tls.sock")
	cmd := &pkgproxyCmd{lxdTLSAddr: "pkgproxy:3143", lxdTLSSocketPath: sockPath}

	cert, _, err := ensureLxdTLSCert(t.TempDir())
	if err != nil {
		t.Fatalf("ensureLxdTLSCert: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	server, ln, err := cmd.newLxdTLSServer(context.Background(), http.NotFoundHandler(), cert, logger)
	if err != nil {
		t.Fatalf("newLxdTLSServer: %v", err)
	}

	defer func() { _ = ln.Close() }()

	if _, ok := ln.Addr().(*net.UnixAddr); !ok {
		t.Errorf("listener address type = %T, want *net.UnixAddr", ln.Addr())
	}

	if _, err := os.Stat(sockPath); err != nil {
		t.Errorf("stat socket: %v", err)
	}

	if server.TLSConfig == nil || len(server.TLSConfig.Certificates) != 1 {
		t.Error("server.TLSConfig does not carry the given certificate")
	}
}

// TestNewLxdTLSServer_NoSocketPath_ListensTCP is the regression case:
// with -lxd-tls-socket-path unset (the default), behavior is unchanged
// from before #18 — a real TCP bind on -lxd-tls-addr.
func TestNewLxdTLSServer_NoSocketPath_ListensTCP(t *testing.T) {
	cmd := &pkgproxyCmd{lxdTLSAddr: "127.0.0.1:0"}

	cert, _, err := ensureLxdTLSCert(t.TempDir())
	if err != nil {
		t.Fatalf("ensureLxdTLSCert: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	_, ln, err := cmd.newLxdTLSServer(context.Background(), http.NotFoundHandler(), cert, logger)
	if err != nil {
		t.Fatalf("newLxdTLSServer: %v", err)
	}

	defer func() { _ = ln.Close() }()

	if _, ok := ln.Addr().(*net.TCPAddr); !ok {
		t.Errorf("listener address type = %T, want *net.TCPAddr", ln.Addr())
	}
}

// TestBindOptionalListener_EmptyPath_NoListener confirms the "not
// requested" case bindOptionalListener exists to short-circuit: contentLn/
// lxdTLSContentLn in RunFlag must stay nil, with no error, when their flag
// wasn't set.
func TestBindOptionalListener_EmptyPath_NoListener(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	ln, err := bindOptionalListener(context.Background(), "", "content socket", logger)
	if err != nil {
		t.Fatalf("bindOptionalListener: %v", err)
	}

	if ln != nil {
		t.Errorf("listener = %v, want nil", ln)
	}
}

// TestBindOptionalListener_Path_ListensUnix confirms the additive-listener
// case: a UNIX socket is bound at socketPath, same as listenAt itself
// (bindOptionalListener is a thin wrapper adding only the "not requested"
// short-circuit and the label used in its error log).
func TestBindOptionalListener_Path_ListensUnix(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "content.sock")
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	ln, err := bindOptionalListener(context.Background(), sockPath, "content socket", logger)
	if err != nil {
		t.Fatalf("bindOptionalListener: %v", err)
	}

	defer func() { _ = ln.Close() }()

	if _, ok := ln.Addr().(*net.UnixAddr); !ok {
		t.Errorf("listener address type = %T, want *net.UnixAddr", ln.Addr())
	}
}

// TestWarnIgnoredLxdTLSSocketFlag_PathSet_LogsWarning covers the fix for
// the silent-drop case a code review flagged: an operator who sets
// -lxd-tls-content-socket-path (or -lxd-tls-socket-path) while the LXD
// HTTPS listener isn't coming up at all (LXD side disabled, or
// -lxd-tls-addr off) used to get no diagnostic at all — the socket they
// asked for just never appeared.
func TestWarnIgnoredLxdTLSSocketFlag_PathSet_LogsWarning(t *testing.T) {
	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))

	warnIgnoredLxdTLSSocketFlag(logger, lxdTLSContentSocketPathFlagName, "/run/pkgproxy/lxd-tls-content.sock")

	out := buf.String()
	if !strings.Contains(out, "level=WARN") {
		t.Errorf("expected a WARN-level log line, got:\n%s", out)
	}

	if !strings.Contains(out, "-lxd-tls-content-socket-path") || !strings.Contains(out, "/run/pkgproxy/lxd-tls-content.sock") {
		t.Errorf("expected the flag name and path in the log line, got:\n%s", out)
	}
}

// TestWarnIgnoredLxdTLSSocketFlag_PathUnset_NoLog is the regression case:
// nothing is logged when the flag was never set — the common case
// shouldn't get a spurious warning on every startup.
func TestWarnIgnoredLxdTLSSocketFlag_PathUnset_NoLog(t *testing.T) {
	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))

	warnIgnoredLxdTLSSocketFlag(logger, lxdTLSContentSocketPathFlagName, "")

	if out := buf.String(); out != "" {
		t.Errorf("expected no log output, got:\n%s", out)
	}
}

func TestNewDockerHandler(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	dir := t.TempDir()

	cmd := &pkgproxyCmd{cacheDir: dir, dockerUpstream: "https://registry.example", dockerRevalidateTTL: 3 * time.Minute}

	h, err := cmd.newDockerHandler(logger, nil)
	if err != nil {
		t.Fatalf("newDockerHandler: %v", err)
	}

	if h == nil || h.Upstream.Host != "registry.example" || h.RevalidateTTL != 3*time.Minute {
		t.Errorf("handler = %+v, want upstream registry.example and a 3m TTL", h)
	}

	if _, err := os.Stat(filepath.Join(dir, "docker")); err != nil {
		t.Errorf("cache directory not created: %v", err)
	}
}

func TestNewDockerHandler_Off(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cmd := &pkgproxyCmd{cacheDir: t.TempDir(), dockerUpstream: offSentinel}

	h, err := cmd.newDockerHandler(logger, nil)
	if h != nil || err != nil {
		t.Errorf("newDockerHandler(off) = %v, %v; want nil, nil", h, err)
	}
}

func TestNewDockerHandler_BadUpstream(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cmd := &pkgproxyCmd{cacheDir: t.TempDir(), dockerUpstream: "://bad"}

	if _, err := cmd.newDockerHandler(logger, nil); err == nil {
		t.Error("newDockerHandler accepted an unparseable upstream")
	}
}

func TestPkgproxy_Help(t *testing.T) {
	inv := invoke(t, appName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(cmdtest.CannedOutput(`<IGNORE>
Usage: pkgproxy [OPTIONS]

Run the caching proxy for apt, snaps, Go modules, Docker images and LXD
images.

Every option can also be set with an environment variable: PKGPROXY_
followed by the option's name in capitals, with - replaced by _, such as
PKGPROXY_REVALIDATE_TTL. An option on the command line wins.

Available options:
  -addr string
    <TAB>address to listen on for all clients and the setup page; setup instructions name it even when -socket-path is set (default ":3142")
  -admin-socket-path string
    <TAB>UNIX socket that "pkgproxyctl cache", "offline", "setup lxd" and "setup snapcraft" use to change pkgproxy (default: $SNAP_COMMON/admin.sock in the snap, otherwise /run/pkgproxy/admin.sock)
  -auto-offline value
    <TAB>go offline while this machine is, whatever -offline-mode says: "off" never does; "network" does while it has no network, airplane mode included; "airplane-mode" does while all its radios are off; both work on Linux only; a change made with "pkgproxyctl offline" holds until the machine next goes offline (default "`+defaultAutoOffline().String()+`")
  -cache-dir string
    <TAB>directory that holds the cache (default "/var/cache/pkgproxy")
  -check-config
    <TAB>validate the flags and PKGPROXY_* environment variables, then exit without starting the daemon
  -content-socket-path string
    <TAB>also listen on this UNIX socket, to share this cache with another snap through a content interface
  -docker-revalidate-ttl duration
    <TAB>how long a Docker image tag is served from the cache before it is checked for updates (default 5m0s)
  -docker-upstream string
    <TAB>registry to fetch Docker Hub images from, or "off" to turn off the Docker Hub mirror (default "https://registry-1.docker.io")
  -fill-drain-timeout duration
    <TAB>how long a package download that failed its hash check keeps going to the clients already receiving it before it is thrown away (default 10m0s)
  -go-base-path string
    <TAB>URL path of the Go module proxy, part of the GOPROXY address (default "/go")
  -go-revalidate-ttl duration
    <TAB>how long Go module version lists are served from the cache before they are checked for updates (default 5m0s)
  -go-sumdb string
    <TAB>checksum database Go modules are checked against before they are cached, or "off" to cache them unchecked (default "sum.golang.org")
  -go-upstream string
    <TAB>Go module proxy to fetch modules from (default "https://proxy.golang.org")
  -lxd-base-path string
    <TAB>URL path that LXD image servers are served under, each at <path>/<name> (default "/lxd")
  -lxd-checkpoint-interval duration
    <TAB>how often the hashes of LXD image files are saved to disk (default 30s)
  -lxd-remote value
    <TAB>LXD image server to cache, as name=url; repeatable; name= drops a default; "off" caches none (default: craft-com.ubuntu.cloud-buildd, craft-com.ubuntu.cloud-buildd-daily, pkgproxy-images, pkgproxy-ubuntu, pkgproxy-ubuntu-daily)
  -lxd-revalidate-ttl duration
    <TAB>how long LXD image lists are served from the cache before they are checked for updates (default 5m0s)
  -lxd-tls-addr string
    <TAB>address of the HTTPS listener lxc needs for image servers, with a self-signed certificate kept in -cache-dir; "off" turns it off; setup instructions name it even when -lxd-tls-socket-path is set (default ":3143")
  -lxd-tls-content-socket-path string
    <TAB>also serve the HTTPS listener on this UNIX socket, like -content-socket-path does for -addr
  -lxd-tls-socket-path string
    <TAB>serve the HTTPS listener on this UNIX socket instead of -lxd-tls-addr; setup instructions still name -lxd-tls-addr
  -min-forced-revalidate-interval duration
    <TAB>how long after checking an apt index pkgproxy keeps serving it from the cache even when a client asks for a fresh copy (default 30s)
  -offline
    <TAB>same as "-offline-mode offline"; "-offline=false" is "-offline-mode never"
  -offline-mode value
    <TAB>when to contact upstreams: "never" goes online as needed (the default); "store-overloaded" leaves an upstream that shows trouble alone for a while and serves from the cache meanwhile; "offline" serves only from the cache and contacts no upstream; change it at run time with "pkgproxyctl offline"
  -public-url value
    <TAB>address, as http://host[:port], that the setup page tells visitors to use (default: the address they reached it by)
  -read-header-timeout duration
    <TAB>how long to wait for a client to send its request headers (default 30s)
  -revalidate-ttl duration
    <TAB>how long apt indexes are served from the cache before they are checked for updates (default 5m0s)
  -setup-page
    <TAB>serve a page at / that shows visitors how to use this pkgproxy, with its setup scripts under /setup/ (default true)
  -shutdown-grace duration
    <TAB>how long requests in progress get to finish when pkgproxy is asked to stop (default 10s)
  -snap-external-url string
    <TAB>address, as http://host[:port], that snapd clients reach pkgproxy at, used in the download links it hands them (default: the address they reached it by)
  -snap-revalidate-ttl duration
    <TAB>how long snap details and assertions are served from the cache before they are checked for updates (default 5m0s)
  -snap-store-url string
    <TAB>Snap Store API to fetch snaps and assertions from (default "https://api.snapcraft.io")
  -socket-path string
    <TAB>listen on this UNIX socket instead of -addr; setup instructions still name -addr
  -stats-checkpoint-interval duration
    <TAB>how often the statistics are saved to disk; a crash loses what changed since (default 30s)
  -stats-socket-path string
    <TAB>UNIX socket that "pkgproxyctl stats", "open" and "setup" read from (default: $SNAP_COMMON/stats.sock in the snap, otherwise /run/pkgproxy/stats.sock)
  -upstream-idle-timeout duration
    <TAB>how long an upstream may send nothing before its request fails; 0 waits forever (default 1m0s)
`)))
}

func TestPkgproxy_CheckConfig(t *testing.T) {
	inv := invoke(t, appName, "-check-config", "-addr", testAddr, "-lxd-remote", "off")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(""),
		inv.ExpectStderr(""))
}

// TestPkgproxy_CheckConfigListenAddrs checks that -check-config, which
// the snap's configure hook runs, accepts what the daemon can listen on
// and name in its setup instructions, and refuses, naming the flag, what
// it cannot: "snap set pkgproxy addr=nonsense" used to succeed, and the
// daemon then failed to start. Nothing is bound: the addresses are in
// use or not on this machine.
func TestPkgproxy_CheckConfigListenAddrs(t *testing.T) {
	for _, args := range [][]string{
		{"-addr", ":3142"},
		{"-addr", "127.0.0.1:0"},
		{"-addr", "192.0.2.1:65535"},
		{"-addr", "[::1]:3142"},
		{"-addr", "[fe80::1%eth0]:3142"},
		{"-addr", "proxy.example:3142"},
		{"-lxd-tls-addr", ":8443"},
		{"-lxd-tls-addr", "[::]:3143"},
		{"-lxd-tls-addr", "off"},
	} {
		inv := invoke(t, append([]string{appName, "-check-config", "-lxd-remote", "off"}, args...)...)
		check(t, inv.ExpectExitCode(0), inv.ExpectStdout(""), inv.ExpectStderr(""))
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-addr", "nonsense"}, `cannot use -addr "nonsense": it must be host:port or :port, such as ":3142" or "127.0.0.1:3142"`},
		{[]string{"-addr", "::1:3142"}, `cannot use -addr "::1:3142": it must be host:port or :port`},
		{[]string{"-addr", ":99999"}, `cannot use -addr ":99999": the port must be a number from 0 to 65535`},
		{[]string{"-addr", ":http"}, `cannot use -addr ":http": the port must be a number from 0 to 65535`},
		{[]string{"-addr", "127.0.0.1:"}, `cannot use -addr "127.0.0.1:": the port must be a number from 0 to 65535`},
		{[]string{"-addr", "no such host:3142"}, `cannot use -addr "no such host:3142": "no such host" is neither an IP address nor a host name`},
		{[]string{"-lxd-tls-addr", "nonsense"}, `cannot use -lxd-tls-addr "nonsense": it must be host:port or :port`},
		{[]string{"-lxd-tls-addr", ":-1"}, `cannot use -lxd-tls-addr ":-1": the port must be a number from 0 to 65535`},
	} {
		inv := invoke(t, append([]string{appName, "-check-config"}, tc.args...)...)
		check(t, inv.ExpectExitCode(1), inv.ExpectStdout(""), inv.ExpectStderrFragment(cmdtest.CannedOutput("pkgproxy error: "+tc.want)))
	}

	// The snap's options reach the daemon as PKGPROXY_* variables.
	t.Setenv("PKGPROXY_LXD_TLS_ADDR", "nonsense")

	inv := invoke(t, appName, "-check-config")
	check(t, inv.ExpectExitCode(1), inv.ExpectStdout(""),
		inv.ExpectStderr("pkgproxy error: cannot use -lxd-tls-addr \"nonsense\": it must be host:port or :port, such as \":3142\" or \"127.0.0.1:3142\"\n"))
}

func TestPkgproxy_CheckConfigOffline(t *testing.T) {
	inv := invoke(t, appName, "-check-config", "-offline", "-addr", testAddr, "-lxd-remote", "off")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout(""),
		inv.ExpectStderr(""))
}

func TestPkgproxy_CheckConfigOfflineModes(t *testing.T) {
	for _, mode := range []string{"never", "store-overloaded", "offline"} {
		inv := invoke(t, appName, "-check-config", "-offline-mode", mode, "-addr", testAddr, "-lxd-remote", "off")
		check(t,
			inv.ExpectExitCode(0),
			inv.ExpectStdout(""),
			inv.ExpectStderr(""))
	}
}

func TestPkgproxy_CheckConfigBadOfflineMode(t *testing.T) {
	inv := invoke(t, appName, "-check-config", "-offline-mode", "airplane")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("Usage: pkgproxy [OPTIONS]\n"),
		inv.ExpectStderrFragment("invalid value \"airplane\" for flag -offline-mode: unknown offline mode \"airplane\" (want \"never\", \"store-overloaded\" or \"offline\")\n"))
}

func TestPkgproxy_CheckConfigAutoOffline(t *testing.T) {
	for _, trigger := range []string{"off", "network", "airplane-mode"} {
		inv := invoke(t, appName, "-check-config", "-auto-offline", trigger, "-addr", testAddr, "-lxd-remote", "off")
		check(t,
			inv.ExpectExitCode(0),
			inv.ExpectStdout(""),
			inv.ExpectStderr(""))
	}
}

// TestPkgproxy_CheckConfigBadAutoOffline pins that a boolean is not taken
// for a trigger: each trigger has one spelling.
func TestPkgproxy_CheckConfigBadAutoOffline(t *testing.T) {
	inv := invoke(t, appName, "-check-config", "-auto-offline", "true")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("invalid value \"true\" for flag -auto-offline: unknown automatic offline trigger \"true\" (want \"off\", \"network\" or \"airplane-mode\")\n"))
}

// TestPkgproxy_CheckConfigOfflineConflict checks that -offline and
// -offline-mode, from flags or the environment, are refused when they name
// different modes, whatever their order.
func TestPkgproxy_CheckConfigOfflineConflict(t *testing.T) {
	for _, args := range [][]string{
		{"-offline", "-offline-mode", "store-overloaded"},
		{"-offline-mode", "store-overloaded", "-offline"},
		{"-offline=false", "-offline-mode", "offline"},
	} {
		argv := append([]string{appName, "-check-config"}, args...)

		inv := invoke(t, argv...)
		check(t,
			inv.ExpectExitCode(1),
			inv.ExpectStdout(""),
			inv.ExpectStderrFragment("pkgproxy error: cannot use \"-offline="))
	}

	t.Setenv("PKGPROXY_OFFLINE", "true")
	t.Setenv("PKGPROXY_OFFLINE_MODE", "store-overloaded")

	inv := invoke(t, appName, "-check-config")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderr("pkgproxy error: cannot use \"-offline=true\" with \"-offline-mode store-overloaded\": \"-offline=true\" means \"-offline-mode offline\"\n"))
}

func TestPkgproxy_CheckConfigOfflineAgree(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want offline.Mode
	}{
		{[]string{"-offline", "-offline-mode", "offline"}, offline.ModeOffline},
		{[]string{"-offline=false", "-offline-mode", "never"}, offline.ModeNever},
		{[]string{"-offline-mode", "store-overloaded"}, offline.ModeStoreOverloaded},
	} {
		if cmd := offlineWiringCmd(t, tc.args...); cmd.offlineMode != tc.want {
			t.Errorf("%q: mode %s, want %s", tc.args, cmd.offlineMode, tc.want)
		}
	}

	// The command line does not beat the environment across the two
	// names: they would disagree.
	t.Setenv("PKGPROXY_OFFLINE", "true")

	inv := invoke(t, appName, "-check-config", "-offline-mode", "never")
	check(t, inv.ExpectExitCode(1), inv.ExpectStderrFragment("cannot use \"-offline=true\" with \"-offline-mode never\""))
}

func TestPkgproxy_CheckConfigBadFlag(t *testing.T) {
	inv := invoke(t, appName, "-check-config", "-revalidate-ttl", "soon")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("Usage: pkgproxy [OPTIONS]\n"),
		inv.ExpectStderrFragment("pkgproxy error: invalid value \"soon\" for flag -revalidate-ttl: parse error\n"))
}

// TestPkgproxy_CheckConfigBadEnv checks that a PKGPROXY_* variable is
// validated like the flag it sets.
func TestPkgproxy_CheckConfigBadEnv(t *testing.T) {
	t.Setenv("PKGPROXY_REVALIDATE_TTL", "soon")

	inv := invoke(t, appName, "-check-config")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderr("pkgproxy error: PKGPROXY_REVALIDATE_TTL=\"soon\": parse error\n"))
}

// TestPkgproxy_RejectsArguments checks that the daemon refuses positional
// arguments, which it used to ignore, before it even checks its config.
func TestPkgproxy_RejectsArguments(t *testing.T) {
	inv := invoke(t, appName, "-check-config", "-addr", testAddr, "-lxd-remote", "off", "serve")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("Usage: pkgproxy [OPTIONS]\n"),
		inv.ExpectStderrFragment("\npkgproxy error: cannot run pkgproxy: unexpected arguments: \"serve\"\n"))
}
