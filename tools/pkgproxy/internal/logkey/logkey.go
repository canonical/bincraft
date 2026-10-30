// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package logkey names the slog attribute keys shared across pkgproxy's
// packages, so a log line's shape doesn't depend on which package emitted
// it.
package logkey

// Attribute keys.
const (
	Error           = "error"
	Key             = "key"
	Hash            = "hash"
	Expected        = "expected"
	Got             = "got"
	Path            = "path"
	Status          = "status"
	Method          = "method"
	URL             = "url"
	RemoteAddr      = "remote_addr"
	Bytes           = "bytes"
	Duration        = "duration"
	Handler         = "handler"
	Outcome         = "outcome"
	ContentEncoding = "content_encoding"
	Response        = "response"
	Host            = "host"
	Level           = "level"
	// AssertionsFetched and ChainsIncomplete are what a snap refresh
	// fetched ahead (see snapproxy's prefetchAssertions).
	AssertionsFetched = "assertions_fetched"
	ChainsIncomplete  = "chains_incomplete"
)
