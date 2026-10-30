// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestListen_SocketPath_IgnoresUmask reproduces the bug found testing
// pkgproxy embedded in a snapd daemon (umask 0022): a UNIX socket file
// created without widening the umask ends up mode 0755, unusable by an
// unprivileged peer process (e.g. image-garden's nc -U relay) since
// UNIX socket connect(2) requires write permission on the socket inode.
func TestListen_SocketPath_IgnoresUmask(t *testing.T) {
	oldUmask := syscall.Umask(0o022)
	defer syscall.Umask(oldUmask)

	sockPath := filepath.Join(t.TempDir(), "pkgproxy.sock")

	ln, err := listenAt(context.Background(), sockPath, "")
	if err != nil {
		t.Fatalf("listenAt() error = %v", err)
	}

	defer func() { _ = ln.Close() }()

	info, err := os.Stat(sockPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}

	if got := info.Mode().Perm(); got != 0o777 {
		t.Errorf("socket mode = %o, want 0777 (umask must not restrict it)", got)
	}
}
