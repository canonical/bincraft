// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"path/filepath"
	"testing"
)

func TestDefaultStatsSocketPath_PrefersSnapCommon(t *testing.T) {
	t.Setenv("SNAP_COMMON", "/var/snap/pkgproxy/common")

	got := defaultStatsSocketPath()
	want := "/var/snap/pkgproxy/common/stats.sock"

	if got != want {
		t.Errorf("defaultStatsSocketPath() = %q, want %q", got, want)
	}
}

func TestDefaultStatsSocketPath_NonSnapUsesRunDir(t *testing.T) {
	t.Setenv("SNAP_COMMON", "")

	got := defaultStatsSocketPath()
	want := filepath.Join(defaultRunDir, "stats.sock")

	if got != want {
		t.Errorf("defaultStatsSocketPath() = %q, want %q (/run/pkgproxy, the FHS/systemd-RuntimeDirectory= convention)", got, want)
	}
}
