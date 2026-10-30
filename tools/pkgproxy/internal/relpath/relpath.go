// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package relpath validates client-supplied relative path strings that
// will be joined onto a trusted root. internal/store/fslocal's key
// validation needs a "no parent-directory escape, no absolute path"
// check; this package holds that one implementation so later callers
// with the same need can share it instead of copying it.
package relpath

import (
	"path"
	"strings"
)

// Clean normalizes rest via path.Clean and reports whether the result is
// safe to join onto a trusted root: not ".", not "..", and no "../" or
// "/" prefix (a parent-directory escape or an absolute path).
func Clean(rest string) (clean string, ok bool) {
	clean = path.Clean(rest)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false
	}

	return clean, true
}
