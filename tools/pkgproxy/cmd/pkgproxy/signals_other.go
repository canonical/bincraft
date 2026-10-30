// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package main

import "os"

// shutdownSignals are the signals that start a graceful shutdown. Only the
// interrupt is portable. Windows has no SIGTERM that a service manager sends
// to a Go process, and the other systems without the unix build tag have no
// service manager that pkgproxy is packaged for.
var shutdownSignals = []os.Signal{os.Interrupt}
