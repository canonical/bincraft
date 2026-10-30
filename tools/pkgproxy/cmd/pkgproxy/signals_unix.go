// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import (
	"os"
	"syscall"
)

// shutdownSignals are the signals that start a graceful shutdown. SIGINT is
// a terminal's Ctrl-C. SIGTERM is what systemd and snapd send to stop a
// service, so leaving it out would kill the daemon at once, with in-flight
// requests cut off and no stats checkpoint, instead of draining.
var shutdownSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}
