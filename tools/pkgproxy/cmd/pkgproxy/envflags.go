// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// envPrefix is prepended to a flag's upper-cased name to form the
// environment variable that sets it: -snap-revalidate-ttl is
// PKGPROXY_SNAP_REVALIDATE_TTL. The snap's daemon wrapper maps `snap set`
// keys onto the same variables, so all three configuration routes share
// one naming rule.
const envPrefix = "PKGPROXY_"

// envName returns the environment variable that sets the flag called name.
func envName(name string) string {
	return envPrefix + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// applyEnvDefaults sets every flag in fl that has a non-empty environment
// variable (see envName) to that value. It must run before the command line
// is parsed, so an explicit flag overrides the environment, which in turn
// overrides the built-in default.
func applyEnvDefaults(fl *flag.FlagSet, getenv func(string) string) error {
	var err error

	fl.VisitAll(func(f *flag.Flag) {
		v := getenv(envName(f.Name))
		if v == "" || err != nil {
			return
		}

		if setErr := fl.Set(f.Name, v); setErr != nil {
			err = l10n.D.Errorf("%s=%q: %w", envName(f.Name), v, setErr)
		}
	})

	return err
}
