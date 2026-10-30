// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
)

// defaultCacheDir is the daemon's own -cache-dir default outside a snap
// (packaging always passes -cache-dir explicitly — see snap/snapcraft.yaml
// — so this is only ever reached running as a plain system daemon).
// /var/cache/pkgproxy follows the same FHS convention systemd's own
// CacheDirectory= service directive creates and owns for you; running
// unprivileged without that (or an equivalent pre-created, owned
// directory) means passing -cache-dir explicitly instead.
const defaultCacheDir = "/var/cache/pkgproxy"

// defaultRunDir is where the stats socket lives outside a snap, by the
// same FHS/systemd RuntimeDirectory= convention as defaultCacheDir —
// ephemeral, tmpfs-backed, distinct from the persistent cache.
const defaultRunDir = "/run/pkgproxy"

// snapCommonEnvVar is the environment variable snapd sets to this snap's
// own persistent data directory (e.g. /var/snap/pkgproxy/common) for
// every app in the snap — checked by both defaultStatsSocketPath and
// defaultAdminSocketPath below, the two places this codebase picks a
// snap-aware default over an FHS one (internal/lxdprovision.Dir does the
// same check independently, since it can't import from cmd/pkgproxy).
const snapCommonEnvVar = "SNAP_COMMON"

// defaultStatsSocketName is the filename both the daemon (-stats-socket-
// path's default) and pkgproxyctl (-socket-path's default) resolve to
// when neither flag is given explicitly, so packaging doesn't have to
// pass either flag just to agree with itself, and can't have its two
// halves drift onto different filenames the way a hand-maintained pair
// of snapcraft.yaml command lines once did (gitlab.com/zygoon/pkgproxy,
// pkgproxy's own snap vs. image-garden's, before this existed).
const defaultStatsSocketName = "stats.sock"

// defaultStatsSocketPath returns the stats socket path to use when
// neither the daemon's -stats-socket-path nor pkgproxyctl's -socket-path
// was given explicitly. Two well-defined cases:
//
//   - Inside a snap (SNAP_COMMON set in the environment): $SNAP_COMMON/
//     stats.sock — the one location every snap that bundles pkgproxy
//     agrees on (this process's own packaging, or a bundling snap like
//     image-garden's), since $SNAP_COMMON is that snap's own directory,
//     inherently unambiguous and always writable/reachable by every app
//     in that snap — no plug needed to reach it.
//   - Otherwise: defaultRunDir/stats.sock (/run/pkgproxy/stats.sock) —
//     the FHS/systemd-RuntimeDirectory= convention, independent of
//     whatever -cache-dir happens to be (cache and runtime state don't
//     share a lifecycle: /run is tmpfs, cleared every boot; the cache
//     isn't). listenAt creates this directory (mode 0755) if it doesn't
//     already exist, same as fslocal.New already does for -cache-dir.
func defaultStatsSocketPath() string {
	if snapCommon := os.Getenv(snapCommonEnvVar); snapCommon != "" {
		return filepath.Join(snapCommon, defaultStatsSocketName)
	}

	return filepath.Join(defaultRunDir, defaultStatsSocketName)
}

// defaultAdminSocketName is the filename both the daemon (-admin-socket-
// path's default) and pkgproxyctl (its setup subcommands' printed curl
// commands) resolve to when -admin-socket-path isn't given explicitly —
// same rationale as defaultStatsSocketName.
const defaultAdminSocketName = "admin.sock"

// defaultAdminSocketPath returns the admin API socket path to use when
// -admin-socket-path wasn't given explicitly — same two cases as
// defaultStatsSocketPath, just a different socket file. Deliberately a
// separate socket from the stats one (internal/statsapi), even though
// both are local-only control channels a snap's other apps can already
// reach unauthenticated: stats is read-only by construction (see
// statsapi.Handler's doc comment) and safe to leave broadly reachable,
// while the admin API (internal/adminapi) is mutating — it writes files
// under internal/lxdprovision.Dir() on the caller's behalf, invalidates
// cache entries and switches offline mode — so it gets its own socket rather
// than diluting stats's "read-only by construction" guarantee, even
// though nothing yet restricts who can reach either one beyond ambient
// UNIX socket file permissions.
func defaultAdminSocketPath() string {
	if snapCommon := os.Getenv(snapCommonEnvVar); snapCommon != "" {
		return filepath.Join(snapCommon, defaultAdminSocketName)
	}

	return filepath.Join(defaultRunDir, defaultAdminSocketName)
}
