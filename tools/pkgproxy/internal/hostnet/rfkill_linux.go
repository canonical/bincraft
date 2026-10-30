// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package hostnet

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// rfkillRoot is where the kernel lists the radios: one rfkillN directory,
// a link into /sys/devices, per radio.
const rfkillRoot = "/sys/class/rfkill"

// rfkillUnblocked is the RFKILL_STATE of a radio that may transmit; 0 is
// blocked in software and 2 in hardware.
const rfkillUnblocked = "1"

// airplaneMode reports whether root lists at least one radio and every one
// is blocked, as GNOME defines airplane mode (gsd-rfkill-manager). A
// machine with no radios is never in airplane mode. Each radio's state is
// read from its uevent file, which a strictly confined snap may read.
func airplaneMode(root string) (bool, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	radios := 0

	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(root, e.Name(), "uevent"))
		if errors.Is(err, fs.ErrNotExist) {
			continue // unplugged since the listing
		}

		if err != nil {
			return false, err
		}

		state, ok := ueventValue(data, "RFKILL_STATE")
		if !ok {
			continue
		}

		if state == rfkillUnblocked {
			return false, nil
		}

		radios++
	}

	return radios > 0, nil
}

// ueventValue returns the value of key in the KEY=value lines of a uevent
// file.
func ueventValue(data []byte, key string) (string, bool) {
	for line := range bytes.Lines(data) {
		k, v, ok := bytes.Cut(bytes.TrimRight(line, "\n"), []byte("="))
		if ok && string(k) == key {
			return string(v), true
		}
	}

	return "", false
}
