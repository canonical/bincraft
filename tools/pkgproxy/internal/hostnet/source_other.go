// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package hostnet

import (
	"runtime"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// NewSource returns the host's Source. Only Linux has one.
func NewSource() (Source, error) {
	return nil, l10n.D.Errorf("cannot follow whether this machine is offline on %s: not supported", runtime.GOOS)
}
