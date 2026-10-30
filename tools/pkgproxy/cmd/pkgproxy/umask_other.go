// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package main

// clearUmask does nothing where there is no umask. Windows has no umask, and
// the access to a listening socket is decided by the directory it is in.
func clearUmask() func() { return func() {} }
