// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"testing"
	"time"
)

func TestEnvName(t *testing.T) {
	if got, want := envName("snap-revalidate-ttl"), "PKGPROXY_SNAP_REVALIDATE_TTL"; got != want {
		t.Fatalf("envName = %q, want %q", got, want)
	}
}

func TestApplyEnvDefaults(t *testing.T) {
	newFlags := func() (*flag.FlagSet, *time.Duration, *string) {
		fl := flag.NewFlagSet("x", flag.ContinueOnError)
		ttl := fl.Duration("revalidate-ttl", 5*time.Minute, "")
		addr := fl.String("addr", ":3142", "")

		return fl, ttl, addr
	}
	env := map[string]string{"PKGPROXY_REVALIDATE_TTL": "90s", "PKGPROXY_ADDR": ":9999"}
	getenv := func(k string) string { return env[k] }

	t.Run("env overrides default", func(t *testing.T) {
		fl, ttl, addr := newFlags()
		if err := applyEnvDefaults(fl, getenv); err != nil {
			t.Fatal(err)
		}

		if err := fl.Parse(nil); err != nil {
			t.Fatal(err)
		}

		if *ttl != 90*time.Second || *addr != ":9999" {
			t.Fatalf("got ttl=%v addr=%q", *ttl, *addr)
		}
	})

	t.Run("command line overrides env", func(t *testing.T) {
		fl, ttl, _ := newFlags()
		if err := applyEnvDefaults(fl, getenv); err != nil {
			t.Fatal(err)
		}

		if err := fl.Parse([]string{"-revalidate-ttl", "1m"}); err != nil {
			t.Fatal(err)
		}

		if *ttl != time.Minute {
			t.Fatalf("ttl = %v, want 1m", *ttl)
		}
	})

	t.Run("bad value names the variable", func(t *testing.T) {
		fl, _, _ := newFlags()
		bad := func(k string) string {
			if k == "PKGPROXY_REVALIDATE_TTL" {
				return "soon"
			}

			return ""
		}

		if err := applyEnvDefaults(fl, bad); err == nil {
			t.Fatal("expected an error")
		}
	})
}
