// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package cachekey turns an incoming proxy request URL into a canonical
// cache key plus the caching policy that applies to it. See
// docs/design/apt.md §4 and §7.3.
package cachekey

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/apt"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// Archive root path segments recognized in a request URL.
const (
	rootDists = "dists"
	rootPool  = "pool"
)

// Policy is the caching behavior that applies to a resolved request.
type Policy int

const (
	// PolicyImmutable covers pool/** and dists/**/by-hash/** — fetch
	// once, verify hash, cache forever, never revalidate.
	PolicyImmutable Policy = iota
	// PolicyRevalidate covers dists/** metadata (Release, Packages,
	// Sources, ...) — cache with a TTL, revalidate via conditional GET.
	PolicyRevalidate
	// PolicyPassthroughOnly covers anything outside the archive roots
	// we recognize — proxied without caching.
	PolicyPassthroughOnly
)

func (p Policy) String() string {
	switch p {
	case PolicyImmutable:
		return "immutable"
	case PolicyRevalidate:
		return "revalidate"
	case PolicyPassthroughOnly:
		return "passthrough-only"
	default:
		return fmt.Sprintf("Policy(%d)", int(p))
	}
}

// Resolved is the outcome of resolving one request URL.
type Resolved struct {
	// Key is the canonical cache key: "<archiveID>/<path>", where path
	// is reqURL's path from its "dists/" or "pool/" segment onward and
	// archiveID includes the host and the path prefix before that segment.
	Key string
	// ArchivePath is Key with the archiveID prefix stripped — the path
	// relative to the archive root, e.g. "pool/main/a/apt/apt.deb". This
	// is what index.Lookup.ExpectedHash and apt.ReleaseFile.Entries key
	// on.
	ArchivePath string
	// ArchiveID identifies the archive: the request host plus any path
	// prefix before "dists/"/"pool/", e.g. "archive.ubuntu.com/ubuntu" or
	// "origin.archive.neon.kde.org/unstable" (mirror-alias heuristics are
	// out of scope in v1 — see docs/design/apt.md §4.1).
	ArchiveID string
	Policy    Policy
	// OriginURL is the URL to use if we must fetch from upstream.
	OriginURL string
	// KnownHash is set for a dists/**/by-hash/<ALGO>/<hex> request: the
	// hash is literally the URL (docs/design/apt.md §4.2), so it's known
	// immediately from the request itself, with no index.Lookup needed
	// (and no "gap": a by-hash path is never listed as an index.Lookup
	// key, since that key space is Release-entry paths like
	// "main/binary-amd64/Packages.xz", not by-hash paths).
	KnownHash    apt.Hash
	HasKnownHash bool
}

// byHashRE matches a dists/**/by-hash/<ALGO>/<hex> suffix, capturing the
// algorithm directory name and hex digest — which, per the Debian
// repository format, are spelled exactly like apt.Hash.Algo ("SHA256",
// "SHA1", "MD5Sum") and its Hex.
var byHashRE = regexp.MustCompile(`/by-hash/([^/]+)/([0-9a-fA-F]+)$`)

// Resolver resolves request URLs to cache keys and policies.
type Resolver interface {
	Resolve(reqURL *url.URL) (Resolved, error)
}

// PathResolver is the v1 Resolver: path-normalized keys (docs/design/apt.md
// §4.1) with no mirror-alias configuration (also §4.1), so ArchiveID is always
// derived from the request host and path prefix. The zero value is ready to
// use.
type PathResolver struct{}

// Resolve implements the resolution described in docs/design/apt.md §4.1 and
// §7.3. Only plain http:// requests are supported; the proxy handler is
// responsible for rejecting https:// / CONNECT before calling this (see
// docs/design.md §1 non-goals).
func (PathResolver) Resolve(reqURL *url.URL) (Resolved, error) {
	if reqURL.Host == "" {
		return Resolved{}, l10n.D.Errorf("the request for %q names no host, as a proxy request must", reqURL)
	}

	path := reqURL.Path

	idx, root := findArchiveRoot(path)
	if idx < 0 {
		return Resolved{
			ArchiveID: reqURL.Hostname(),
			Policy:    PolicyPassthroughOnly,
			OriginURL: reqURL.String(),
		}, nil
	}

	archiveID := archiveIDFor(reqURL.Hostname(), path[:idx])
	archivePath := path[idx:]
	policy, knownHash, hasKnownHash := policyFor(root, archivePath)

	return Resolved{
		Key:          archiveID + "/" + archivePath,
		ArchivePath:  archivePath,
		ArchiveID:    archiveID,
		Policy:       policy,
		OriginURL:    reqURL.String(),
		KnownHash:    knownHash,
		HasKnownHash: hasKnownHash,
	}, nil
}

// policyFor returns the policy of archivePath, which starts with root,
// and the hash a by-hash path names.
func policyFor(root, archivePath string) (policy Policy, knownHash apt.Hash, hasKnownHash bool) {
	if root == rootPool {
		return PolicyImmutable, apt.Hash{}, false
	}

	// root == "dists"
	if m := byHashRE.FindStringSubmatch(archivePath); m != nil {
		return PolicyImmutable, apt.Hash{Algo: m[1], Hex: strings.ToLower(m[2])}, true
	}

	return PolicyRevalidate, apt.Hash{}, false
}

// KeyPolicy returns the policy of the object cached at key, a Key that
// Resolve returned: the one Resolve gave the request for it. Its first
// segment is the host, which is never taken for an archive root.
func KeyPolicy(key string) Policy {
	_, rest, _ := strings.Cut(key, "/")
	rest = "/" + rest

	idx, root := findArchiveRoot(rest)
	if idx < 0 {
		return PolicyPassthroughOnly
	}

	policy, _, _ := policyFor(root, rest[idx:])

	return policy
}

// archiveIDFor joins host with the path prefix that precedes the archive
// root ("dists/" or "pool/"), dropping empty segments so "//dists" and
// "/dists" name the same archive. The prefix is identifying — KDE Neon
// serves its editions as "<host>/unstable/..." and "<host>/release/..." —
// so it must not be collapsed into the host alone.
func archiveIDFor(host, prefix string) string {
	var segments []string

	for seg := range strings.SplitSeq(prefix, "/") {
		if seg != "" {
			segments = append(segments, seg)
		}
	}

	return strings.Join(append([]string{host}, segments...), "/")
}

// findArchiveRoot finds the first "dists/" or "pool/" path segment and
// returns its start index and which root it was ("dists" or "pool"), or
// (-1, "") if neither appears as a full path segment.
func findArchiveRoot(path string) (int, string) {
	trimmed := strings.TrimPrefix(path, "/")
	offset := len(path) - len(trimmed)

	segments := strings.Split(trimmed, "/")
	pos := 0

	for _, seg := range segments {
		if seg == rootDists || seg == rootPool {
			return offset + pos, seg
		}

		pos += len(seg) + 1
	}

	return -1, ""
}
