// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package enumutil holds tiny constants shared by otherwise-unrelated
// packages' enum types, so their String() methods agree on vocabulary
// (e.g. the fallback for a value outside the enum) without importing one
// another.
package enumutil

// UnknownLabel is the String() fallback for an enum value outside its
// known set.
const UnknownLabel = "unknown"
