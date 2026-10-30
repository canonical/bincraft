// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package lxdprovision

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDir_UsesSnapCommonWhenSet verifies Dir() prefers $SNAP_COMMON/lxd
// over the FHS fallback whenever the environment variable is set —
// matching the daemon's own $SNAP_COMMON, since WriteFiles/RemoveAll
// must always agree with wherever the LXD profile's disk devices/raw.lxc
// hook actually point.
func TestDir_UsesSnapCommonWhenSet(t *testing.T) {
	t.Setenv("SNAP_COMMON", "/var/snap/pkgproxy/common")

	want := "/var/snap/pkgproxy/common/lxd"
	if got := Dir(); got != want {
		t.Errorf("Dir() = %q, want %q", got, want)
	}
}

// TestDir_FallsBackWithoutSnapCommon verifies Dir() falls back to the
// plain-FHS path when $SNAP_COMMON is unset and no snap LXD socket is
// present (a non-snap pkgproxy driving a deb/package LXD, which runs in
// the host mount namespace and can read any host path).
func TestDir_FallsBackWithoutSnapCommon(t *testing.T) {
	t.Setenv("SNAP_COMMON", "")
	pointSnapSocketAt(t, filepath.Join(t.TempDir(), "no-such-socket"))

	want := "/var/lib/pkgproxy/lxd"
	if got := Dir(); got != want {
		t.Errorf("Dir() = %q, want %q", got, want)
	}
}

// TestDir_UsesSnapVisibleDirForSnapLxd verifies that a non-snap pkgproxy
// (SNAP_COMMON unset) driving a snap LXD (its unix socket present)
// provisions under /var/snap/pkgproxy/common/lxd — the path snap LXD's
// mount namespace materializes — rather than the /var/lib path a snap
// LXD cannot see (which would make the pre-start hook fail forkstart
// with status 127).
func TestDir_UsesSnapVisibleDirForSnapLxd(t *testing.T) {
	t.Setenv("SNAP_COMMON", "")
	pointSnapSocketAt(t, realSocket(t))

	want := "/var/snap/pkgproxy/common/lxd"
	if got := Dir(); got != want {
		t.Errorf("Dir() = %q, want %q", got, want)
	}
}

// TestDir_SnapCommonWinsOverSnapLxd verifies an explicit $SNAP_COMMON
// takes precedence over snap-LXD detection: a pkgproxy snap already
// lives under /var/snap, which any LXD can see, so it keeps its own
// $SNAP_COMMON/lxd rather than the shared snap-visible path.
func TestDir_SnapCommonWinsOverSnapLxd(t *testing.T) {
	t.Setenv("SNAP_COMMON", "/var/snap/pkgproxy/instance")
	pointSnapSocketAt(t, realSocket(t))

	want := "/var/snap/pkgproxy/instance/lxd"
	if got := Dir(); got != want {
		t.Errorf("Dir() = %q, want %q", got, want)
	}
}

// pointSnapSocketAt overrides the package's lxdSnapSocketPath for the
// duration of a test, restoring it afterward.
func pointSnapSocketAt(t *testing.T, path string) {
	t.Helper()

	orig := lxdSnapSocketPath
	lxdSnapSocketPath = path

	t.Cleanup(func() { lxdSnapSocketPath = orig })
}

// realSocket returns the path of a real unix socket created in a temp
// dir, so Dir()'s "is it a socket" check (Mode()&os.ModeSocket) passes.
func realSocket(t *testing.T) string {
	t.Helper()

	ln, err := net.Listen("unix", filepath.Join(t.TempDir(), "lxd.sock"))
	if err != nil {
		t.Fatalf("creating temp unix socket: %v", err)
	}

	t.Cleanup(func() { _ = ln.Close() })

	return ln.Addr().String()
}

// TestWriteFiles_WritesAllThreeFilesWithExpectedContent verifies
// WriteFiles creates Dir() and writes the apt config, snapd config, and
// https-rewrite hook script with the expected content, and that the
// hook script ends up executable.
func TestWriteFiles_WritesAllThreeFilesWithExpectedContent(t *testing.T) {
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	if err := WriteFiles("10.0.2.2", ":3142"); err != nil {
		t.Fatalf("WriteFiles() error = %v", err)
	}

	aptConf, err := os.ReadFile(AptConfPath())
	if err != nil {
		t.Fatalf("reading %s: %v", AptConfPath(), err)
	}

	if want := `Acquire::http::Proxy "http://10.0.2.2:3142";` + "\n" + `Acquire::Retries::Delay "false";` + "\n"; string(aptConf) != want {
		t.Errorf("apt conf = %q, want %q", aptConf, want)
	}

	snapdConf, err := os.ReadFile(SnapdConfPath())
	if err != nil {
		t.Fatalf("reading %s: %v", SnapdConfPath(), err)
	}

	if want := "[Service]\nEnvironment=SNAPPY_FORCE_API_URL=http://10.0.2.2:3142\n"; string(snapdConf) != want {
		t.Errorf("snapd conf = %q, want %q", snapdConf, want)
	}

	hook, err := os.ReadFile(HTTPSRewriteHookPath())
	if err != nil {
		t.Fatalf("reading %s: %v", HTTPSRewriteHookPath(), err)
	}

	if string(hook) != HTTPSRewriteHookScript {
		t.Errorf("hook script content = %q, want %q", hook, HTTPSRewriteHookScript)
	}

	info, err := os.Stat(HTTPSRewriteHookPath())
	if err != nil {
		t.Fatalf("stat %s: %v", HTTPSRewriteHookPath(), err)
	}

	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("hook script mode = %v, want an executable bit set", info.Mode())
	}
}

// TestWriteFiles_ReExecutableAfterSecondRun verifies a second WriteFiles
// call (a repeat "setup lxd" run) still leaves the hook script
// executable, even though os.WriteFile's mode argument only applies when
// it creates a file — a pre-existing file from the first run keeps
// whatever mode it already had unless chmod'd explicitly every time.
func TestWriteFiles_ReExecutableAfterSecondRun(t *testing.T) {
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	if err := WriteFiles("10.0.2.2", ":3142"); err != nil {
		t.Fatalf("first WriteFiles() error = %v", err)
	}

	if err := os.Chmod(HTTPSRewriteHookPath(), 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	if err := WriteFiles("10.0.2.3", ":3142"); err != nil {
		t.Fatalf("second WriteFiles() error = %v", err)
	}

	info, err := os.Stat(HTTPSRewriteHookPath())
	if err != nil {
		t.Fatalf("stat %s: %v", HTTPSRewriteHookPath(), err)
	}

	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("hook script mode after second WriteFiles = %v, want an executable bit set", info.Mode())
	}
}

// TestWriteFiles_OverwritesExistingHookExecutable verifies the
// atomic-write path leaves a pre-existing hook executable after a repeat
// WriteFiles, without any separate chmod step: the mode is set on the
// temp file before rename, so overwriting a 0o644 hook restores 0o755.
func TestWriteFiles_OverwritesExistingHookExecutable(t *testing.T) {
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	if err := WriteFiles("10.0.2.2", ":3142"); err != nil {
		t.Fatalf("first WriteFiles() error = %v", err)
	}

	// Simulate a hook that lost its executable bit (e.g. a profile left
	// over from an interrupted earlier run).
	if err := os.Chmod(HTTPSRewriteHookPath(), 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	if err := WriteFiles("10.0.2.3", ":3142"); err != nil {
		t.Fatalf("second WriteFiles() error = %v", err)
	}

	if err := VerifyFiles(); err != nil {
		t.Errorf("VerifyFiles() after re-write error = %v, want nil", err)
	}
}

// TestWriteFiles_LeavesNoTempFiles verifies the atomic write cleans up
// its ".tmp-*" scratch files on success, so Dir() contains exactly the
// three provisioned files and nothing else.
func TestWriteFiles_LeavesNoTempFiles(t *testing.T) {
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	if err := WriteFiles("10.0.2.2", ":3142"); err != nil {
		t.Fatalf("WriteFiles() error = %v", err)
	}

	entries, err := os.ReadDir(Dir())
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}

	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("Dir() contains leftover temp file %q", e.Name())
		}
	}

	if len(entries) != 3 {
		t.Errorf("Dir() has %d entries, want exactly 3 (apt, snapd, hook)", len(entries))
	}
}

// TestVerifyFiles_MissingHook verifies VerifyFiles reports a descriptive
// error naming the hook when Dir() holds the two configs but the hook is
// absent — the exact half-provisioned state that otherwise surfaces as
// LXC's opaque "forkstart: exit status 1".
func TestVerifyFiles_MissingHook(t *testing.T) {
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	if err := WriteFiles("10.0.2.2", ":3142"); err != nil {
		t.Fatalf("WriteFiles() error = %v", err)
	}

	if err := os.Remove(HTTPSRewriteHookPath()); err != nil {
		t.Fatalf("removing hook: %v", err)
	}

	err := VerifyFiles()
	if err == nil {
		t.Fatal("VerifyFiles() = nil, want an error for a missing hook")
	}

	if !strings.Contains(err.Error(), HTTPSRewriteHookPath()) {
		t.Errorf("VerifyFiles() error = %v, want it to name %s", err, HTTPSRewriteHookPath())
	}
}

// TestVerifyFiles_NonExecutableHook verifies VerifyFiles rejects a hook
// that exists but lost its executable bit — LXC execs the hook directly,
// so a non-executable hook fails forkstart just like a missing one.
func TestVerifyFiles_NonExecutableHook(t *testing.T) {
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	if err := WriteFiles("10.0.2.2", ":3142"); err != nil {
		t.Fatalf("WriteFiles() error = %v", err)
	}

	if err := os.Chmod(HTTPSRewriteHookPath(), 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	err := VerifyFiles()
	if err == nil {
		t.Fatal("VerifyFiles() = nil, want an error for a non-executable hook")
	}

	if !strings.Contains(err.Error(), "not executable") {
		t.Errorf("VerifyFiles() error = %v, want it to mention executability", err)
	}
}

// TestVerifyFiles_EmptyDir verifies VerifyFiles reports the first missing
// file when nothing was ever provisioned (Dir() doesn't exist yet).
func TestVerifyFiles_EmptyDir(t *testing.T) {
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	if err := VerifyFiles(); err == nil {
		t.Error("VerifyFiles() = nil on a never-provisioned Dir(), want an error")
	}
}

// TestRemoveAll_RemovesDir verifies RemoveAll deletes Dir() and
// everything under it.
func TestRemoveAll_RemovesDir(t *testing.T) {
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	if err := WriteFiles("10.0.2.2", ":3142"); err != nil {
		t.Fatalf("WriteFiles() error = %v", err)
	}

	if err := RemoveAll(); err != nil {
		t.Fatalf("RemoveAll() error = %v", err)
	}

	if _, err := os.Stat(Dir()); !os.IsNotExist(err) {
		t.Errorf("Dir() = %q still exists after RemoveAll(), stat err = %v", Dir(), err)
	}
}

// TestRemoveAll_NoopWhenDirMissing verifies RemoveAll succeeds even when
// Dir() was never created — undo run without a prior apply, or run
// twice.
func TestRemoveAll_NoopWhenDirMissing(t *testing.T) {
	t.Setenv("SNAP_COMMON", filepath.Join(t.TempDir(), "common"))

	if err := RemoveAll(); err != nil {
		t.Errorf("RemoveAll() on a never-created Dir() error = %v, want nil", err)
	}
}

// TestHTTPSRewriteHookScript_IsValidShell guards the script constant
// itself against a syntax error — `sh -n` is a parse-only check, no
// execution.
func TestHTTPSRewriteHookScript_IsValidShell(t *testing.T) {
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available in this environment")
	}

	cmd := exec.Command(shPath, "-n")
	cmd.Stdin = strings.NewReader(HTTPSRewriteHookScript)

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sh -n rejected HTTPSRewriteHookScript: %v\noutput: %s", err, out)
	}
}
