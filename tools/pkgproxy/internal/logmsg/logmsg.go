// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package logmsg names the log messages/response text internal/proxy,
// internal/snapproxy, internal/gomodproxy, and internal/lxdproxy share:
// their fetch-then-cache-then-serve paths are independent implementations
// (see snapproxy's package doc — a reverse-relay, not a forward proxy)
// but deliberately mirror each other's structure, so an operator grepping
// logs across all of them sees the same wording for the same failure.
package logmsg

const (
	// CannotFetchFromUpstream is logged when the fetch that follows a cache
	// miss (or a revalidation) fails outright.
	CannotFetchFromUpstream = "cannot fetch from upstream"
	// UnexpectedUpstreamStatus is logged when an upstream answers a fetch
	// with a status other than 200.
	UnexpectedUpstreamStatus = "unexpected upstream status"
	// StaleServed is logged when the revalidation of a cached entry
	// fails and the stale entry is served instead of failing the
	// request.
	StaleServed = "cannot fetch from upstream, serving the cached copy"
	// CacheEntryMissingAfterFetch is logged when a Store.Stat right
	// after a successful fetch-and-commit still reports the entry
	// missing — a store invariant violation, not a client-facing error.
	CacheEntryMissingAfterFetch = "cache entry missing after fetch"
	// MethodNotAllowed is the response body for a request whose method
	// isn't GET/HEAD, on a reverse-relay handler whose protocol surface
	// is GET-only by definition.
	MethodNotAllowed = "method not allowed"
	// CannotStoreCacheEntry is logged when a freshly fetched object
	// cannot be stored (store.Put); the caller still serves it from
	// memory, so this is diagnostic, not request-failing.
	CannotStoreCacheEntry = "cannot store cache entry"
	// CannotCommitCacheEntry is logged when updating a cache entry's
	// metadata fails.
	CannotCommitCacheEntry = "cannot commit cache entry"
	// CannotTakeOverConnection is the error of a Hijack through a
	// ResponseWriter wrapper whose underlying writer cannot be hijacked,
	// which a CONNECT tunnel needs.
	CannotTakeOverConnection = "cannot take over the connection to tunnel it"
)
