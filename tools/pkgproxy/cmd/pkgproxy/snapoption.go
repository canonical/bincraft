// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

// snapNameEnvVar is the environment variable snapd sets to the name of the
// snap an app belongs to, without an instance key.
const snapNameEnvVar = "SNAP_NAME"

// snapctlCommand is snapd's command for a snap to talk to snapd with.
const snapctlCommand = "snapctl"

// snapctlTimeout bounds one snapctl call. snapctl asks snapd, which is
// normally quick, but must not hold an admin request forever.
const snapctlTimeout = 30 * time.Second

// offlineModePersister returns how a mode set at run time is kept across
// restarts: in pkgproxy's own snap, as the offline-mode snap option, which
// snap/local/bin/pkgproxy-env hands to the next start of the daemon.
// Anywhere else, including a snap that bundles pkgproxy under its own name
// and options, it returns nil: there is nothing to keep it in, and the mode
// lasts until a restart.
func offlineModePersister(getenv func(string) string) func(context.Context, offline.Mode) error {
	if getenv(snapNameEnvVar) != appName {
		return nil
	}

	return persistOfflineModeSnapOption
}

// persistOfflineModeSnapOption runs "snapctl set offline-mode=<mode>". Run
// by an app rather than a hook, snapctl commits the option at once and
// does not run the configure hook, so it does not restart the daemon. The
// mode is written even when it is never, the default, so that a later
// change of the default does not override an explicit choice.
func persistOfflineModeSnapOption(ctx context.Context, mode offline.Mode) error {
	// The mode is already in effect: finish keeping it even if the client
	// that asked for it hangs up.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), snapctlTimeout)
	defer cancel()

	option := offlineModeFlagName + "=" + mode.String()

	out, err := exec.CommandContext(ctx, snapctlCommand, "set", option).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return l10n.D.Errorf("cannot set snap option %s: %w: %s", option, err, msg)
		}

		return l10n.D.Errorf("cannot set snap option %s: %w", option, err)
	}

	return nil
}
