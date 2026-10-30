// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package cacheusage

import (
	"io/fs"
	"syscall"
)

// diskUsage returns the bytes info's file takes on disk: its allocated
// blocks, as du counts them.
func diskUsage(info fs.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return int64(st.Blocks) * 512
	}

	return info.Size()
}

// deviceOf returns the device of the file system info's file is on.
//
// Here and in DiskSpace, the integer conversions are not redundant on
// every GOARCH: the field types of syscall.Stat_t and syscall.Statfs_t
// vary between them.
func deviceOf(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}

	return 0
}

// statfs returns the space left for unprivileged users, and the size, of
// the file system dir is on.
func statfs(dir string) (sp Space, supported bool, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return Space{}, true, err
	}

	bsize := int64(st.Bsize)
	if st.Frsize > 0 {
		bsize = int64(st.Frsize)
	}

	return Space{Free: int64(st.Bavail) * bsize, Total: int64(st.Blocks) * bsize}, true, nil
}
