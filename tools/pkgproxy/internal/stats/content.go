// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/cachekey"
	"gitlab.com/zygoon/pkgproxy/internal/gomod"
)

// IsContent reports whether key, a cache key of the given kind (TypeApt,
// TypeSnap, ...), names content rather than metadata. Content is what a
// client downloads to install or build: apt's pool/** files and
// dists/**/by-hash/** indexes, Go modules' .zip and .mod files, LXD's
// image files, snaps and Docker image blobs. Serving it from the cache is
// a download saved. Metadata is the small, mutable documents that say
// what content there is: apt's dists/** indexes outside by-hash, Go
// modules' list, @latest and .info, LXD's index and catalogs, all of them
// revalidated with the upstream as they age.
//
// The classification is by key alone, so it applies to the statistics
// saved by any pkgproxy, whenever they were recorded.
func IsContent(kind, key string) bool {
	switch kind {
	case TypeApt:
		// Immutable is exactly pool/** and dists/**/by-hash/**.
		return cachekey.KeyPolicy(key) == cachekey.PolicyImmutable
	case TypeGoMod:
		return gomod.ImmutableKey(key)
	case TypeLxd:
		// internal/lxdproxy serves every path ending in ".json" as
		// metadata, and anything else as an image file.
		return !strings.HasSuffix(key, ".json")
	case TypeSnap, TypeDocker:
		// Only blobs are recorded.
		return true
	}

	return false
}
