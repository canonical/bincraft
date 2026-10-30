// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package lxdprovision writes the host-side files that pkgproxy's LXD
// build-container profile (see cmd/pkgproxy/cmd_setup_lxd.go) points its
// disk devices and raw.lxc pre-start hook at: an apt forward-proxy
// config, a snapd SNAPPY_FORCE_API_URL drop-in, and the https-rewrite
// hook script itself.
//
// These used to be written by the piped `pkgproxyctl setup lxd`/`setup
// snapcraft` script directly (plain `mkdir`/`echo`/`cat` shell commands)
// — which needed root, since Dir() lives under a root-owned directory.
// Writing them here instead, called from internal/adminapi's mutating
// control-socket endpoint by the already-privileged pkgproxy daemon on
// the operator's behalf, removes that requirement: the operator's
// unprivileged `curl --unix-socket <admin-socket> -X POST ...` triggers
// the write, but never touches the filesystem itself. See
// docs/design/build-containers.md §16.9.
package lxdprovision

import (
	"fmt"
	"os"
	"path/filepath"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// snapCommonEnvVar is the environment variable snapd sets to this snap's
// own persistent data directory. Duplicated from cmd/pkgproxy's own
// constant of the same name (rather than imported) since this package
// can't import from cmd/pkgproxy (a "main" package) — SNAP_COMMON is a
// stable, well-known name across the whole snapd ecosystem, safe to name
// twice.
const snapCommonEnvVar = "SNAP_COMMON"

// lxdSnapSocketPath is where the snap install of LXD (the default on
// Ubuntu) puts its unix socket. Its presence is how Dir() tells a snap
// LXD apart from a deb/package one — mirrored by cmd/pkgproxy's
// lxdSocketPath, which picks the same socket to talk to. Duplicated here
// (not imported) for the same "main package" reason as snapCommonEnvVar.
//
// It's a var (not a const) so tests can point it at a temp path to
// exercise both the snap-LXD and deb-LXD branches of Dir() regardless of
// whether this machine happens to have a snap LXD installed.
var lxdSnapSocketPath = "/var/snap/lxd/common/lxd/unix.socket"

// fhsDir is the plain-FHS provisioning directory used when LXD is a
// deb/package install (whose daemon runs in the host's own mount
// namespace and so can read any host path).
const fhsDir = "/var/lib/pkgproxy/lxd"

// snapVisibleDir returns the provisioning directory a snap LXD can
// actually see. The LXD snap runs in its own mount namespace where /var
// is a synthetic snapfuse view: it materializes /var/snap/<name> (a
// bind of the host's real /var/snap) but NOT arbitrary /var/lib/<name>
// paths — the host's real /var/lib is only reachable inside the snap via
// /var/lib/snapd/hostfs. A pre-start hook or disk-device source under
// /var/lib/pkgproxy is therefore invisible to a snap LXD, and LXC fails
// the container's forkstart with the opaque "Script exited with status
// 127" (the shell can't find the hook program). /var/snap/pkgproxy is
// the one pkgproxy-writable location a snap LXD materializes, so that's
// where the files must go whenever a snap LXD will consume them.
func snapVisibleDir() string {
	return "/var/snap/pkgproxy/common/lxd"
}

// Dir returns the directory the provisioning files below live under. The
// path must be visible to the LXD daemon that will read it, which depends
// on how LXD — not pkgproxy — is installed:
//
//   - An explicit $SNAP_COMMON (pkgproxy itself running as a snap) always
//     wins: $SNAP_COMMON/lxd. That's already under /var/snap, which any
//     LXD can see, so it's correct for both snap and non-snap LXD.
//   - Otherwise, if the LXD on this machine is the snap (its unix socket
//     exists at lxdSnapSocketPath), the snap-visible path snapVisibleDir()
//     — because a snap LXD's mount namespace can't see /var/lib/pkgproxy
//     (see snapVisibleDir). This matters for a host-built (non-snap)
//     pkgproxy driving the default Ubuntu snap LXD: the files must land
//     where that snap LXD can read them.
//   - Otherwise (a deb/package LXD, which runs in the host mount
//     namespace and can read any host path), the plain-FHS fhsDir.
//
// Both the daemon's WriteFiles and the profile's raw.lxc/disk-device
// references go through Dir(), so they always agree on the same path.
func Dir() string {
	if snapCommon := os.Getenv(snapCommonEnvVar); snapCommon != "" {
		return filepath.Join(snapCommon, "lxd")
	}

	if fi, err := os.Stat(lxdSnapSocketPath); err == nil && (fi.Mode()&os.ModeSocket) != 0 {
		return snapVisibleDir()
	}

	return fhsDir
}

// AptConfPath returns the host path under Dir() that WriteFiles writes
// the apt forward-proxy config to — the bind-mount source side of the
// LXD profile's apt disk device (see cmd/pkgproxy/cmd_setup_lxd.go).
func AptConfPath() string {
	return filepath.Join(Dir(), "apt-proxy.conf")
}

// SnapdConfPath returns the host path under Dir() that WriteFiles writes
// the snapd SNAPPY_FORCE_API_URL drop-in to — the bind-mount source side
// of the LXD profile's snapd disk device.
func SnapdConfPath() string {
	return filepath.Join(Dir(), "snapd-proxy.conf")
}

// HTTPSRewriteHookPath returns the host path under Dir() that WriteFiles
// writes HTTPSRewriteHookScript to — the target of the LXD profile's
// raw.lxc lxc.hook.pre-start line.
func HTTPSRewriteHookPath() string {
	return filepath.Join(Dir(), "https-rewrite-hook.sh")
}

// HTTPSRewriteHookScript is an LXC lxc.hook.pre-start script: it
// rewrites Ubuntu's own well-known archive mirror hostnames from
// https:// to http:// wherever they appear in the not-yet-booted
// container's own apt sources files — needed because pkgproxy's apt
// proxy is a forward proxy (docs/design/apt.md §3): an https:// source gets
// blindly CONNECT-tunneled and never cached, and Ubuntu 24.04+ ships
// https:// URIs by default in its deb822 sources.
//
// LXC hands a pre-start hook $LXC_ROOTFS_PATH — the container's rootfs,
// live on the host filesystem, fully unpacked but before the
// container's own init ever starts — so this can sed it directly, no
// in-container agent needed. Live-verified end to end
// (gitlab.com/zygoon/pkgproxy#22): a throwaway profile/container showed
// a file written via $LXC_ROOTFS_PATH from the hook present via `lxc
// exec` after boot, and the sed regex itself was checked against a
// realistic https-sourced *.sources file.
//
// This script must never exit non-zero: LXC treats any pre-start hook
// failure as fatal to the container's startup (reproduced live — a
// broken hook here doesn't just skip the rewrite, it prevents every
// container attached to that profile from starting at all), so every
// step is best-effort and the script unconditionally exits 0 at the
// end.
const HTTPSRewriteHookScript = `#!/bin/sh
if [ -n "$LXC_ROOTFS_PATH" ] && [ -d "$LXC_ROOTFS_PATH" ]; then
    sed -i -E "s#https://(archive|security|ports|old-releases)\.ubuntu\.com#http://\1.ubuntu.com#g" \
        "$LXC_ROOTFS_PATH/etc/apt/sources.list" \
        "$LXC_ROOTFS_PATH/etc/apt/sources.list.d/"*.sources \
        2>/dev/null
fi
exit 0
`

// writeFileAtomic writes content to path atomically: it writes to a
// temporary file in the same directory, fsyncs it, then renames it over
// path. A reader (LXC's forkstart, reading the pre-start hook; a
// container's apt/snapd, reading the bind-mounted configs) therefore
// always sees either the complete previous file or the complete new one,
// never a partially-written file — and a crash mid-write leaves the old
// file (or nothing) in place rather than a truncated file the LXD
// profile would still reference. The temp file is removed on any
// failure.
//
// mode is applied to the temp file before the rename, so unlike
// os.WriteFile (whose mode only applies on creation) the final file
// always ends up with exactly mode, even when overwriting a pre-existing
// file — this is what lets WriteFiles guarantee the hook's executable
// bit without a separate chmod afterward.
func writeFileAtomic(path string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)

	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return l10n.D.Errorf("cannot create a temporary file for %s: %w", path, err)
	}

	tmpName := tmp.Name()

	// From here on, any error must remove the temp file so a failed
	// WriteFiles never leaves ".tmp-*" litter in Dir().
	cleanup := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)

		return err
	}

	if err := tmp.Chmod(mode); err != nil {
		return cleanup(l10n.D.Errorf("cannot set the mode of the temporary file for %s: %w", path, err))
	}

	if _, err := tmp.Write(content); err != nil {
		return cleanup(l10n.D.Errorf("cannot write the temporary file for %s: %w", path, err))
	}

	if err := tmp.Sync(); err != nil {
		return cleanup(l10n.D.Errorf("cannot sync the temporary file for %s: %w", path, err))
	}

	if err := tmp.Close(); err != nil {
		return cleanup(l10n.D.Errorf("cannot close the temporary file for %s: %w", path, err))
	}

	if err := os.Rename(tmpName, path); err != nil {
		return cleanup(l10n.D.Errorf("cannot move the temporary file to %s: %w", path, err))
	}

	return nil
}

// VerifyFiles checks that the three provisioning files exist and that
// the https-rewrite hook is executable — the exact conditions an LXD
// profile referencing them needs for a container to start. It returns a
// descriptive error naming the first missing/unreadable/non-executable
// file, so a half-provisioned directory (e.g. a stale profile left
// pointing at a Dir() that was never written, or one a failed write left
// incomplete) is reported clearly instead of surfacing later as LXC's
// opaque "forkstart: exit status 1".
func VerifyFiles() error {
	// statProvisioned stats one provisioning file, returning a
	// descriptive error naming the path when it's absent or not a regular
	// file — the two states that otherwise surface as LXC's opaque
	// "forkstart: exit status 1". Shared by the loop over all three files
	// and the hook's separate executable-bit check below, so the
	// error-wrapping shape lives in exactly one place.
	statProvisioned := func(path string) (os.FileInfo, error) {
		info, err := os.Stat(path)
		if err != nil {
			return nil, l10n.D.Errorf("%s is missing: %w", path, err)
		}

		if !info.Mode().IsRegular() {
			return nil, l10n.D.Errorf("%s is not a regular file (mode %v)", path, info.Mode())
		}

		return info, nil
	}

	for _, path := range []string{AptConfPath(), SnapdConfPath(), HTTPSRewriteHookPath()} {
		if _, err := statProvisioned(path); err != nil {
			return err
		}
	}

	// The hook is the one file LXC execs directly (lxc.hook.pre-start),
	// so it additionally must be executable; a hook that exists but isn't
	// executable fails forkstart exactly like a missing one.
	info, err := statProvisioned(HTTPSRewriteHookPath())
	if err != nil {
		return err
	}

	if info.Mode().Perm()&0o111 == 0 {
		return l10n.D.Errorf("%s is not executable (mode %v)", HTTPSRewriteHookPath(), info.Mode())
	}

	return nil
}

// AptNoRetryDelayConf is the apt configuration line that makes apt retry a
// failed download at once instead of after a delay. Before apt 3.1.3, an
// apt update in which one source fails with a transient error (as one that
// is not cached does while pkgproxy is offline) while the others work can
// hang forever: the delayed retry is never started (LP #2003851, fixed in
// apt 3.1.3, not in Ubuntu 24.04's apt 2.8).
const AptNoRetryDelayConf = `Acquire::Retries::Delay "false";`

// WriteFiles creates Dir() and atomically writes the apt/snapd config
// (targeting host:port — the address pkgproxy is reachable at from
// inside an LXD container, e.g. the LXD bridge gateway IP) and
// HTTPSRewriteHookScript into it, then verifies the result is a
// complete, bootable set (see VerifyFiles). The atomic writes plus the
// post-write verification together guarantee that a nil return means the
// files an LXD profile references are all present and the hook is
// executable — so a container using that profile will not fail to start
// on a missing or partial hook.
func WriteFiles(host, port string) error {
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return l10n.D.Errorf("cannot create %s: %w", Dir(), err)
	}

	// The file is bind-mounted read-only into every container, whatever
	// its apt, so it turns the retry delay off unconditionally: an apt
	// older than 3.1.3 (Ubuntu 24.04's, snapcraft's build bases') needs
	// it, and a newer one only retries at once instead of backing off,
	// which costs nothing against a proxy on the LXD bridge.
	aptConf := fmt.Sprintf("Acquire::http::Proxy \"http://%s%s\";\n%s\n", host, port, AptNoRetryDelayConf)
	if err := writeFileAtomic(AptConfPath(), []byte(aptConf), 0o644); err != nil {
		return err
	}

	snapdConf := fmt.Sprintf("[Service]\nEnvironment=SNAPPY_FORCE_API_URL=http://%s%s\n", host, port)
	if err := writeFileAtomic(SnapdConfPath(), []byte(snapdConf), 0o644); err != nil {
		return err
	}

	if err := writeFileAtomic(HTTPSRewriteHookPath(), []byte(HTTPSRewriteHookScript), 0o755); err != nil {
		return err
	}

	// Cheap self-check: catch a Dir()/path that something else (a stale
	// profile, a permission quirk) made unwritable in a way the writes
	// above didn't surface, before LXC does — with a message that names
	// the file rather than forkstart's bare "exit status 1".
	if err := VerifyFiles(); err != nil {
		return l10n.D.Errorf("cannot check the LXD container configuration files: %w", err)
	}

	return nil
}

// RemoveAll removes Dir() and everything under it — the undo path's
// counterpart to WriteFiles.
func RemoveAll() error {
	if err := os.RemoveAll(Dir()); err != nil {
		return l10n.D.Errorf("cannot remove %s: %w", Dir(), err)
	}

	return nil
}
