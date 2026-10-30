// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package snap holds the subset of Snap Store API v2 protocol knowledge
// pkgproxy acts on. Unlike internal/apt, it does not parse response
// bodies: hashes and structure are self-describing in the JSON responses
// (a "download" object always carries its own "sha3-384" alongside
// "url"), so internal/snapproxy's caching/rewriting decisions are driven
// by request shape (endpoint, assertion type, query params), not by
// parsed content. See docs/design/snap.md.
package snap

import "gitlab.com/zygoon/pkgproxy/internal/enumutil"

// DeviceSeries is the only Snap-Device-Series value the store protocol
// currently defines.
const DeviceSeries = "16"

// Path prefixes for the endpoints internal/snapproxy handles.
const (
	PathRefresh          = "/v2/snaps/refresh"
	PathInfoPrefix       = "/v2/snaps/info/"
	PathFind             = "/v2/snaps/find"
	PathAssertionsPrefix = "/v2/assertions/"
	DownloadPathPrefix   = "/v2/download/sha3-384/"
)

// Assertion request query parameters that select a specific response
// representation rather than just filtering.
const (
	QuerySequence  = "sequence"
	QueryMaxFormat = "max-format"
)

// AssertionMutability classifies an assertion type's caching policy,
// mirroring the immutable/revalidate split docs/design/apt.md §5 uses for
// dists/**.
type AssertionMutability int

const (
	// AssertionImmutable caches forever once fetched.
	AssertionImmutable AssertionMutability = iota
	// AssertionRevalidate caches with a TTL, revalidating against the
	// store after it expires.
	AssertionRevalidate
)

func (m AssertionMutability) String() string {
	switch m {
	case AssertionImmutable:
		return "immutable"
	case AssertionRevalidate:
		return "revalidate"
	default:
		return enumutil.UnknownLabel
	}
}

// immutableTypes are assertion types permanent once issued. snap-revision
// is keyed by the hash of the blob it vouches for. Any assertion can be
// re-issued under its primary key with a higher revision, which snapd
// keeps over the older one, but no snap-revision is known to have been:
// they are all at revision 0 (no revision header).
var immutableTypes = map[string]bool{
	"snap-revision": true,
}

// revisedTypes are assertion types the store re-issues under the same
// primary key with a higher revision, so a cached copy revalidates even
// when a sequence is asked for. account-key is keyed by the hash of its
// public key, and yet the store's own signing key and the root key are at
// revision 2: a new revision can extend a key's validity (until) or change
// its constraints, and a client handed an old one forever could stop
// trusting what the key signs.
var revisedTypes = map[string]bool{
	"account-key": true,
}

// resequencableTypes are "head"/sequence-forming assertion types that can
// be updated or resequenced over time (new entries, revocations) — so a
// fetch with no pinned sequence is mutable and needs revalidation. This
// classification is not confirmed against the store for every type (see
// docs/design/snap.md).
var resequencableTypes = map[string]bool{
	"account":          true,
	"snap-declaration": true,
	"store":            true,
	"validation-set":   true,
}

// MutabilityFor returns the caching policy for assertionType. hasSequence
// is whether the request pinned a specific ?sequence=N: a pinned
// historical sequence point is permanent once issued, so it forces
// AssertionImmutable for any recognized sequence-forming type regardless
// of that type's default.
//
// recognized reports whether assertionType is a type this package knows
// about at all. For an unrecognized type, the returned mutability is
// still AssertionRevalidate — the conservative default, "never treated as
// forever-cacheable" per docs/design/apt.md §5's row for unrecognized shapes
// — but callers that want to log the fact that they're guessing should
// check recognized.
func MutabilityFor(assertionType string, hasSequence bool) (mutability AssertionMutability, recognized bool) {
	switch {
	case immutableTypes[assertionType]:
		return AssertionImmutable, true
	case revisedTypes[assertionType]:
		return AssertionRevalidate, true
	case resequencableTypes[assertionType]:
		if hasSequence {
			return AssertionImmutable, true
		}

		return AssertionRevalidate, true
	default:
		return AssertionRevalidate, false
	}
}
