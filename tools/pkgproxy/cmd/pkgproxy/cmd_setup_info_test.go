// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"path/filepath"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
)

// setupFlags returns a flag set with setup's -addr and -lxd-tls-addr,
// registered the way the setup subcommands register them.
func setupFlags(addr, lxdTLSAddr *string) *flag.FlagSet {
	fl := flag.NewFlagSet("x", flag.ContinueOnError)
	addAddrFlag(context.Background(), fl, addr)
	fl.StringVar(lxdTLSAddr, lxdTLSAddrFlagName, defaultLxdTLSAddr, "")

	return fl
}

// TestApplyDaemonInfo verifies that setup takes its ports from the running
// daemon's /pkgproxy/v1/info, that an explicit flag still wins, and that the
// built-in defaults stay when there is no daemon to ask.
func TestApplyDaemonInfo(t *testing.T) {
	t.Run("daemon overrides default", func(t *testing.T) {
		sockPath := unixServer(t, &statsapi.Handler{Info: statsapi.Info{Addr: ":8080", LXDTLSAddr: ":8443"}})
		t.Setenv(snapCommonEnvVar, filepath.Dir(sockPath))

		var addr, lxdTLSAddr string

		fl := setupFlags(&addr, &lxdTLSAddr)
		if err := fl.Parse(nil); err != nil {
			t.Fatal(err)
		}

		applyDaemonInfo(context.Background(), fl, &addr, &lxdTLSAddr)

		if addr != ":8080" || lxdTLSAddr != ":8443" {
			t.Fatalf("got addr=%q lxdTLSAddr=%q", addr, lxdTLSAddr)
		}
	})

	t.Run("command line overrides daemon", func(t *testing.T) {
		sockPath := unixServer(t, &statsapi.Handler{Info: statsapi.Info{Addr: ":8080", LXDTLSAddr: ":8443"}})
		t.Setenv(snapCommonEnvVar, filepath.Dir(sockPath))

		var addr, lxdTLSAddr string

		fl := setupFlags(&addr, &lxdTLSAddr)
		if err := fl.Parse([]string{"-addr", ":9999"}); err != nil {
			t.Fatal(err)
		}

		applyDaemonInfo(context.Background(), fl, &addr, &lxdTLSAddr)

		if addr != ":9999" || lxdTLSAddr != ":8443" {
			t.Fatalf("got addr=%q lxdTLSAddr=%q", addr, lxdTLSAddr)
		}
	})

	t.Run("no daemon keeps defaults", func(t *testing.T) {
		t.Setenv(snapCommonEnvVar, t.TempDir())

		var addr, lxdTLSAddr string

		fl := setupFlags(&addr, &lxdTLSAddr)
		if err := fl.Parse(nil); err != nil {
			t.Fatal(err)
		}

		applyDaemonInfo(context.Background(), fl, &addr, &lxdTLSAddr)

		if addr != defaultListenAddr || lxdTLSAddr != defaultLxdTLSAddr {
			t.Fatalf("got addr=%q lxdTLSAddr=%q", addr, lxdTLSAddr)
		}
	})
}
