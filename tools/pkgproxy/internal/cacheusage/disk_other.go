// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package cacheusage

import "io/fs"

// diskUsage returns info's file size: without Linux's stat(2) there is no
// portable count of allocated blocks.
func diskUsage(info fs.FileInfo) int64 {
	return info.Size()
}

// deviceOf returns 0: file systems are not told apart here.
func deviceOf(fs.FileInfo) uint64 {
	return 0
}

// statfs is not implemented outside Linux.
func statfs(string) (sp Space, supported bool, err error) {
	return Space{}, false, nil
}
