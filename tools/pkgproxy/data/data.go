// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package data holds pkgproxy's non-code assets, embedded for the
// binaries that serve them: the application icon, which is also the snap's
// icon (snap/snapcraft.yaml).
package data

import _ "embed"

// Icon is the application icon, as SVG.
//
//go:embed pkgproxy.svg
var Icon []byte
