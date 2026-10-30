// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import "syscall"

// clearUmask sets the process umask to zero, so that a socket is created with
// the mode it is given, and returns the function that restores the old one.
func clearUmask() func() {
	old := syscall.Umask(0)

	return func() { syscall.Umask(old) }
}
