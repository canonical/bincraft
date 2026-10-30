// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package gomod implements the pure, network-free logic of the Go module
// proxy protocol (the "GOPROXY protocol", https://go.dev/ref/mod#
// goproxy-protocol — see docs/design/gomod.md §16): parsing a request path into
// the module and endpoint it names, validating the module path and
// version, and building the request's cache key.
//
// The protocol is closed and small — five GET-only endpoint shapes — so
// no protocol state beyond this parsing lives here.
package gomod

import (
	"strings"

	"golang.org/x/mod/module"

	"gitlab.com/zygoon/pkgproxy/internal/enumutil"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// URL path fragments of the GOPROXY protocol, shared between Parse's
// recognition of them and the code below that reconstructs a canonical
// Key from the decoded module.
const (
	pathAtV      = "/@v/"
	pathAtLatest = "/@latest"
	suffixList   = "list"
	suffixInfo   = ".info"
	suffixMod    = ".mod"
	suffixZip    = ".zip"
)

// Endpoint identifies one of the GOPROXY protocol's query shapes.
type Endpoint int

// The protocol's five endpoints, plus an unknown sentinel for paths that
// match none of them.
const (
	// EndpointUnknown is a path that isn't a recognizable protocol request.
	EndpointUnknown Endpoint = iota
	// EndpointList is $base/$module/@v/list.
	EndpointList
	// EndpointInfo is $base/$module/@v/$version.info.
	EndpointInfo
	// EndpointMod is $base/$module/@v/$version.mod.
	EndpointMod
	// EndpointZip is $base/$module/@v/$version.zip.
	EndpointZip
	// EndpointLatest is $base/$module/@latest.
	EndpointLatest
)

// String returns the endpoint's short name, for log lines.
func (e Endpoint) String() string {
	switch e {
	case EndpointList:
		return suffixList
	case EndpointInfo:
		return "info"
	case EndpointMod:
		return "mod"
	case EndpointZip:
		return "zip"
	case EndpointLatest:
		return "latest"
	}

	return enumutil.UnknownLabel
}

// Immutable reports whether this endpoint's response is immutable by
// protocol: .mod and .zip content for a given module@version must be
// byte-identical for all time (clients pin it via go.sum and the checksum
// database), so it's cached forever; list, .info, and @latest change as
// new versions get published, so they're cached with a short TTL instead.
func (e Endpoint) Immutable() bool {
	return e == EndpointMod || e == EndpointZip
}

// ImmutableKey reports whether key, the Key of a Request, names an
// immutable endpoint: .mod or .zip. Only their keys end so; an .info key
// ends in ".info" whatever its version.
func ImmutableKey(key string) bool {
	return strings.HasSuffix(key, suffixMod) || strings.HasSuffix(key, suffixZip)
}

// Request is one parsed GOPROXY protocol request.
type Request struct {
	// Module is the decoded module path (protocol case-decoding applied,
	// so "example.com/!m" decodes to "example.com/M").
	Module string
	// Version is the requested version, empty for List and Latest.
	Version string
	// Endpoint is which of the protocol's five shapes this is.
	Endpoint Endpoint
	// Key is this request's cache key: the protocol's own URL space, the
	// module case-encoded per the protocol joined with the endpoint path.
	// It's deliberately identical to the layout the go command uses for
	// its own module cache (GOMODCACHE/cache/download), so the backing
	// store stays human-inspectable and portable.
	Key string
}

// maxVersionLen bounds a version string's length before the request is
// rejected as malformed instead of cache-keyed. Canonical versions and
// pseudo-versions are far shorter than this; nothing longer is a version
// the go command would ever send.
const maxVersionLen = 256

// DefaultBasePath is the default path prefix the go module proxy serves
// under (the protocol's $base), making the GOPROXY URL
// "http://<host>:<port>/go" — see cmd/pkgproxy's -go-base-path flag.
const DefaultBasePath = "/go"

var (
	errNotARequest  = l10n.D.Errorf("not a Go module proxy request")
	errEmptyModule  = l10n.D.Errorf("the request names no module")
	errEmptyVersion = l10n.D.Errorf("the request names no version")
	errBadVersion   = l10n.D.Errorf("the request names a malformed version")
)

// wrapQuoted wraps err with a %q-quoted detail — the shape every "here's
// specifically what was wrong" error in this package uses, so the offending
// input always renders unambiguously (surrounding whitespace, embedded
// quotes, control characters) rather than however Errorf's %s would print it.
func wrapQuoted(err error, detail string) error {
	return l10n.D.Errorf("%w: %q", err, detail)
}

// Parse parses a protocol request path — the request's path with the
// handler's base prefix already stripped, leading slash included — into a
// Request, or returns an error if the path matches no protocol shape.
//
// The protocol's five shapes are:
//
//	$module/@v/list
//	$module/@v/$version.info
//	$module/@v/$version.mod
//	$module/@v/$version.zip
//	$module/@latest
//
// where $module is case-encoded per the protocol (every uppercase letter
// replaced with "!" followed by its lowercase form) and $version is a
// version string. The module is decoded and validated in all five shapes.
// For .mod and .zip the version must be canonical and consistent with the
// module's major version suffix (module.Check) — those endpoints must
// serve immutable, byte-identical content forever, so only unambiguous
// canonical versions may name them. .info accepts any well-formed version
// token instead: the protocol explicitly allows it to name a branch or
// revision, which the upstream resolves. list and @latest take none.
func Parse(path string) (Request, error) {
	path = strings.TrimPrefix(path, "/")

	if modulePart, ok := strings.CutSuffix(path, pathAtLatest); ok {
		return parseVersionless(modulePart, EndpointLatest, pathAtLatest)
	}

	idx := strings.LastIndex(path, pathAtV)
	if idx < 0 {
		return Request{}, errNotARequest
	}

	encodedModule := path[:idx]
	suffix := path[idx+len(pathAtV):]

	modulePath, keyModule, err := decodeModule(encodedModule)
	if err != nil {
		return Request{}, err
	}

	switch {
	case suffix == suffixList:
		return Request{
			Module:   modulePath,
			Endpoint: EndpointList,
			Key:      keyModule + pathAtV + suffixList,
		}, nil

	case strings.HasSuffix(suffix, suffixInfo):
		version := strings.TrimSuffix(suffix, suffixInfo)
		if err := checkInfoVersion(version); err != nil {
			return Request{}, err
		}

		return Request{
			Module:   modulePath,
			Version:  version,
			Endpoint: EndpointInfo,
			Key:      keyModule + pathAtV + version + suffixInfo,
		}, nil

	case strings.HasSuffix(suffix, suffixMod), strings.HasSuffix(suffix, suffixZip):
		version := strings.TrimSuffix(strings.TrimSuffix(suffix, suffixMod), suffixZip)
		endpoint := EndpointMod
		ext := suffixMod

		if strings.HasSuffix(suffix, suffixZip) {
			endpoint, ext = EndpointZip, suffixZip
		}

		// .mod/.zip responses are immutable for all time and
		// cryptographically pinned by clients, so the version naming them
		// must be canonical and consistent with the module path's major
		// version suffix — "example.com/m/v2" may only be named by a
		// v2.x.y version. module.Check only validates that version is
		// some valid semver for modulePath's major version — it accepts
		// shorthand like "v1.0" (missing patch) — so canonical form is
		// checked separately.
		if err := module.Check(modulePath, version); err != nil {
			return Request{}, err
		}

		if module.CanonicalVersion(version) != version {
			return Request{}, l10n.D.Errorf("%w: %q is not a canonical version", errBadVersion, version)
		}

		return Request{
			Module:   modulePath,
			Version:  version,
			Endpoint: endpoint,
			Key:      keyModule + pathAtV + version + ext,
		}, nil
	}

	return Request{}, wrapQuoted(errNotARequest, path)
}

// parseVersionless builds a List/Latest request from the encoded module
// path part, validating it the same way Parse does for versioned shapes.
func parseVersionless(encodedModule string, endpoint Endpoint, suffix string) (Request, error) {
	modulePath, keyModule, err := decodeModule(encodedModule)
	if err != nil {
		return Request{}, err
	}

	return Request{
		Module:   modulePath,
		Endpoint: endpoint,
		Key:      keyModule + suffix,
	}, nil
}

// decodeModule case-decodes and validates the protocol-encoded module path
// part of a request, returning both the decoded path (for validation and
// checksum-database lookups) and its canonical re-encoding (for the cache
// key, which must use the protocol's own URL space).
func decodeModule(encoded string) (decoded string, canonical string, err error) {
	if encoded == "" {
		return "", "", errEmptyModule
	}

	decoded, err = module.UnescapePath(encoded)
	if err != nil {
		return "", "", err
	}

	if err := module.CheckPath(decoded); err != nil {
		return "", "", err
	}

	canonical, err = module.EscapePath(decoded)
	if err != nil {
		return "", "", err
	}

	return decoded, canonical, nil
}

// checkInfoVersion validates a .info request's version token. Unlike .mod
// and .zip, the protocol allows .info to name a branch or revision as well
// as a canonical version, so only token-level sanity is checked here — the
// upstream proxy is the one that resolves it.
func checkInfoVersion(version string) error {
	if version == "" {
		return errEmptyVersion
	}

	if len(version) > maxVersionLen {
		return l10n.D.Errorf("%w: longer than %d characters", errBadVersion, maxVersionLen)
	}

	for _, r := range version {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return wrapQuoted(errBadVersion, version)
		}
	}

	return nil
}

// ContentType returns the Content-Type to serve for a successful
// response to this endpoint. The protocol doesn't require any particular
// Content-Type (the go client doesn't inspect it), so this is purely
// cosmetic — it just keeps curl-based debugging sane.
func (e Endpoint) ContentType() string {
	switch e {
	case EndpointZip:
		return "application/zip"
	case EndpointInfo, EndpointLatest:
		return httpheader.JSON
	}

	return httpheader.PlainText
}
