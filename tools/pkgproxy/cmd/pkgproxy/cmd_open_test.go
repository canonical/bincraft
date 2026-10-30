// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/go-cmdr/cmdtest"

	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
)

func TestLocalURL(t *testing.T) {
	for _, tt := range []struct{ addr, url string }{
		// Wildcards are listenable, not browsable: use loopback instead.
		{":3142", "http://localhost:3142/"},
		{"0.0.0.0:3142", "http://127.0.0.1:3142/"},
		{"[::]:3142", "http://[::1]:3142/"},
		{"[::1]:8080", "http://[::1]:8080/"},
		{"127.0.0.1:8080", "http://127.0.0.1:8080/"},
		{"192.0.2.7:80", "http://192.0.2.7:80/"},
		{"proxy.example:3142", "http://proxy.example:3142/"},
	} {
		if got, err := localURL(tt.addr); err != nil || got != tt.url {
			t.Errorf("localURL(%q) = %q, %v; want %q", tt.addr, got, err, tt.url)
		}
	}

	for _, addr := range []string{"", "localhost", "::1:3142", "127.0.0.1:", "127.0.0.1:http", "127.0.0.1:0", "127.0.0.1:65536"} {
		if got, err := localURL(addr); err == nil {
			t.Errorf("localURL(%q) = %q, want an error", addr, got)
		}
	}
}

// fakeXdgOpen puts an xdg-open on PATH that records its arguments, one per
// line, in the file it returns the path of, and exits with exitCode.
func fakeXdgOpen(t *testing.T, exitCode string) string {
	t.Helper()

	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + shellQuote(args) + "\nexit " + exitCode + "\n"

	if err := os.WriteFile(filepath.Join(dir, xdgOpenCommand), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir)

	return args
}

// openedURL returns what fakeXdgOpen recorded, or "" when it never ran.
func openedURL(t *testing.T, args string) string {
	t.Helper()

	b, err := os.ReadFile(args)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	} else if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

// openDaemon serves a fake daemon's stats socket answering /pkgproxy/v1/info with
// body, where pkgproxyctl looks for it by default.
func openDaemon(t *testing.T, body string) {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /pkgproxy/v1/info", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})

	t.Setenv(snapCommonEnvVar, filepath.Dir(unixServer(t, mux)))
}

func TestCtlOpen_OpensLocalURL(t *testing.T) {
	sockPath := unixServer(t, &statsapi.Handler{Info: statsapi.Info{Addr: ":8080", LXDTLSAddr: "off", SetupPage: true}})
	t.Setenv(snapCommonEnvVar, filepath.Dir(sockPath))

	args := fakeXdgOpen(t, "0")

	inv := invoke(t, ctlName, openSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("Opening http://localhost:8080/ in your browser.\n"),
		inv.ExpectStderr(""))

	if got := openedURL(t, args); got != "http://localhost:8080/\n" {
		t.Errorf("xdg-open got %q", got)
	}
}

// TestCtlOpen_OlderDaemon checks that a daemon that does not report
// setup_page yet, as during a snap refresh, counts as serving the page.
func TestCtlOpen_OlderDaemon(t *testing.T) {
	openDaemon(t, `{"addr":"0.0.0.0:3142","lxd_tls_addr":":3143"}`)

	args := fakeXdgOpen(t, "0")

	inv := invoke(t, ctlName, openSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("Opening http://127.0.0.1:3142/ in your browser.\n"),
		inv.ExpectStderr(""))

	if got := openedURL(t, args); got != "http://127.0.0.1:3142/\n" {
		t.Errorf("xdg-open got %q", got)
	}
}

func TestCtlOpen_SetupPageOff(t *testing.T) {
	openDaemon(t, `{"addr":":3142","lxd_tls_addr":":3143","setup_page":false}`)

	args := fakeXdgOpen(t, "0")

	t.Setenv(snapInstanceNameEnvVar, "pkgproxy")

	inv := invoke(t, ctlName, openSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderr("pkgproxyctl error: cannot open the setup page: it is turned off. Turn it on with \"sudo snap set pkgproxy setup-page=true\"\n"))

	t.Setenv(snapInstanceNameEnvVar, "")

	inv = invoke(t, ctlName, openSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderr("pkgproxyctl error: cannot open the setup page: it is turned off (-setup-page=false)\n"))

	if got := openedURL(t, args); got != "" {
		t.Errorf("xdg-open ran with %q", got)
	}
}

func TestCtlOpen_NoBrowser(t *testing.T) {
	openDaemon(t, `{"addr":"[::]:3142","lxd_tls_addr":":3143","setup_page":true}`)
	fakeXdgOpen(t, "3")

	inv := invoke(t, ctlName, openSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout("Opening http://[::1]:3142/ in your browser.\n"),
		inv.ExpectStderr("pkgproxyctl error: cannot open http://[::1]:3142/ in a browser: exit status 3. Type that address into your browser yourself\n"))
}

// TestCtlOpen_NotRunning checks that, with no daemon, open retries for
// openStartupWait (on synctest's fake clock) and then names the fix.
func TestCtlOpen_NotRunning(t *testing.T) {
	dir := noDaemon(t)
	args := fakeXdgOpen(t, "0")

	t.Setenv(snapInstanceNameEnvVar, "pkgproxy_test")

	synctest.Test(t, func(t *testing.T) {
		start := time.Now()

		inv := invoke(t, ctlName, openSubcommandName)
		check(t,
			inv.ExpectExitCode(1),
			inv.ExpectStdout(""),
			inv.ExpectStderr(cmdtest.CannedOutput("pkgproxyctl error: cannot open the setup page: pkgproxy is not running. "+
				"Start it with \"sudo snap start pkgproxy_test\" and see why it stopped with \"snap logs pkgproxy_test\": "+
				"cannot reach pkgproxy's stats socket ("+filepath.Join(dir, defaultStatsSocketName)+"): "+
				"Get \"http://pkgproxy-stats/pkgproxy/v1/info\": dial unix "+filepath.Join(dir, defaultStatsSocketName)+": connect: no such file or directory\n")))

		if waited := time.Since(start); waited != openStartupWait {
			t.Errorf("waited %v, want %v", waited, openStartupWait)
		}
	})

	if got := openedURL(t, args); got != "" {
		t.Errorf("xdg-open ran with %q", got)
	}
}

func TestWaitForInfo(t *testing.T) {
	refused := &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}

	t.Run("daemon comes up", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			start, calls := time.Now(), 0

			info, err := waitForInfo(context.Background(), func(context.Context) (openInfo, error) {
				if calls++; calls < 3 {
					return openInfo{}, refused
				}

				return openInfo{Addr: ":3142"}, nil
			}, openStartupWait)
			if err != nil || info.Addr != ":3142" {
				t.Fatalf("got %+v, %v", info, err)
			}

			if waited := time.Since(start); waited != 2*openRetryInterval {
				t.Errorf("waited %v, want %v", waited, 2*openRetryInterval)
			}
		})
	})

	t.Run("other errors are final", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			start, calls := time.Now(), 0
			bad := errors.New("stats API returned HTTP 500")

			_, err := waitForInfo(context.Background(), func(context.Context) (openInfo, error) {
				calls++

				return openInfo{}, bad
			}, openStartupWait)
			if !errors.Is(err, bad) || calls != 1 || time.Since(start) != 0 {
				t.Errorf("got %v after %d calls and %v", err, calls, time.Since(start))
			}
		})
	})

	t.Run("cancelled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()

			start := time.Now()

			_, err := waitForInfo(ctx, func(context.Context) (openInfo, error) {
				return openInfo{}, refused
			}, openStartupWait)
			if !errors.Is(err, syscall.ECONNREFUSED) || time.Since(start) != time.Second {
				t.Errorf("got %v after %v", err, time.Since(start))
			}
		})
	})
}

func TestCtlOpen_Help(t *testing.T) {
	inv := invoke(t, ctlName, openSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`Usage: pkgproxyctl open [OPTIONS]

Open the page the running pkgproxy serves at /, with how to set up this
machine and others, in your browser. The address is the one pkgproxy
listens on, as seen from this machine.

The applications menu entry of the pkgproxy snap runs this. If the entry
seems to do nothing, run pkgproxy.open in a terminal to see why.

Available options:
  -socket-path string
    <TAB>pkgproxy's stats socket (default: $SNAP_COMMON/stats.sock in the snap, otherwise /run/pkgproxy/stats.sock)
`))
}

func TestCtlOpen_RejectsArguments(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, openSubcommandName, "now")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("Usage: pkgproxyctl open [OPTIONS]\n"),
		inv.ExpectStderrFragment("cannot run pkgproxyctl open: unexpected arguments: \"now\"\n"))
}
