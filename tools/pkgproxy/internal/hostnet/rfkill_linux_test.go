// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package hostnet

import (
	"os"
	"path/filepath"
	"testing"
)

// writeRadios makes a fake /sys/class/rfkill with one radio per state.
func writeRadios(t *testing.T, states ...string) string {
	t.Helper()

	root := filepath.Join(t.TempDir(), "rfkill")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}

	for i, state := range states {
		dir := filepath.Join(root, "rfkill"+string(rune('0'+i)))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		uevent := "RFKILL_NAME=phy0\nRFKILL_TYPE=wlan\nRFKILL_INDEX=" + string(rune('0'+i)) + "\nRFKILL_STATE=" + state + "\nRFKILL_HW_BLOCK_REASON=0x0\n"
		if state == "" {
			uevent = "DEVTYPE=other\n"
		}

		if err := os.WriteFile(filepath.Join(dir, "uevent"), []byte(uevent), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return root
}

func TestAirplaneMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		states []string
		want   bool
	}{
		{"no radios", nil, false},
		{"one unblocked", []string{"1"}, false},
		{"soft-blocked", []string{"0"}, true},
		{"hard-blocked", []string{"2"}, true},
		{"all blocked", []string{"0", "2", "0"}, true},
		{"one of three unblocked", []string{"0", "1", "2"}, false},
		{"no state is no radio", []string{""}, false},
		{"no state and blocked", []string{"", "0"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := airplaneMode(writeRadios(t, tc.states...))
			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("airplaneMode = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestAirplaneMode_NoRfkill(t *testing.T) {
	got, err := airplaneMode(filepath.Join(t.TempDir(), "missing"))
	if err != nil || got {
		t.Errorf("airplaneMode = %t, %v; want false, nil", got, err)
	}
}
