// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"regexp"
	"strings"
)

// Request kinds a parsed /v2/ path can name.
const (
	kindPing = iota + 1
	kindManifest
	kindBlob
	kindReferrers
)

const (
	v2Prefix        = "/v2/"
	manifestsMarker = "/manifests/"
	blobsMarker     = "/blobs/"
	referrersMarker = "/referrers/"
	sha256Prefix    = "sha256:"
)

var (
	// nameRE is the repository name grammar from the OCI distribution
	// spec: lower-case path components separated by "/", each made of
	// alphanumeric runs joined by ".", "_", "__" or runs of "-".
	nameRE = regexp.MustCompile(`^[a-z0-9]+(?:(?:\.|_|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:\.|_|__|-+)[a-z0-9]+)*)*$`)
	// tagRE is the tag grammar from the same spec.
	tagRE = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)
	// digestRE accepts only sha256 digests: the one algorithm every
	// registry and client in practice uses, and the only one this
	// proxy knows how to verify.
	digestRE = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
)

// request is a parsed /v2/ request path.
type request struct {
	kind int
	// name is the repository name (kindManifest, kindBlob).
	name string
	// reference is a tag or a digest (kindManifest), or a digest
	// (kindBlob).
	reference string
}

// isDigest reports whether ref is a (sha256) digest rather than a tag.
func isDigest(ref string) bool {
	return digestRE.MatchString(ref)
}

// Matches reports whether urlPath has the shape of a container registry
// API request this package serves: the "/v2/" version check, or a
// manifest, blob or referrers path under it. It is deliberately a cheap shape test,
// used by the gateway to tell registry traffic apart from snap-store
// traffic, which shares the "/v2/" prefix but never has a "manifests",
// "blobs" or "referrers" path component after a repository name — it does not validate
// the repository name or the reference.
func Matches(urlPath string) bool {
	_, ok := parsePath(urlPath)

	return ok
}

// parsePath classifies urlPath, reporting ok=false when it has none of
// the shapes this package serves or names an invalid repository,
// reference or digest.
func parsePath(urlPath string) (request, bool) {
	if urlPath == v2Prefix || urlPath == strings.TrimSuffix(v2Prefix, "/") {
		return request{kind: kindPing}, true
	}

	rest, found := strings.CutPrefix(urlPath, v2Prefix)
	if !found {
		return request{}, false
	}

	kind, marker := kindManifest, manifestsMarker
	idx := strings.LastIndex(rest, manifestsMarker)

	if idx < 0 {
		kind, marker = kindBlob, blobsMarker
		idx = strings.LastIndex(rest, blobsMarker)
	}

	if idx < 0 {
		kind, marker = kindReferrers, referrersMarker
		idx = strings.LastIndex(rest, referrersMarker)
	}

	if idx < 0 {
		return request{}, false
	}

	name, ref := rest[:idx], rest[idx+len(marker):]
	if !nameRE.MatchString(name) {
		return request{}, false
	}

	switch {
	case kind != kindManifest && !isDigest(ref):
		return request{}, false
	case kind == kindManifest && !isDigest(ref) && !tagRE.MatchString(ref):
		return request{}, false
	}

	return request{kind: kind, name: name, reference: ref}, true
}
