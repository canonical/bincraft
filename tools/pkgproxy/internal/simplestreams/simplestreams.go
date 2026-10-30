// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package simplestreams parses the two JSON document shapes LXD's
// simplestreams image-server protocol serves: the top-level stream index
// (streams/v1/index.json) and a per-content-id product catalog (e.g.
// streams/v1/images.json). See docs/design/lxd.md §17.2.
//
// Every path either document names is relative to the mirror root, so
// unlike internal/snap's rewritten CDN URLs, nothing here ever needs to
// rewrite a URL — internal/lxdproxy relays these documents' bytes
// unmodified and only reads them, as a side effect, to learn which blob
// paths exist and what SHA256 they're expected to have (see
// internal/lxdindex).
package simplestreams

import "path"

// DefaultBasePath is the default path prefix pkgproxy's LXD simplestreams
// proxy is served under, e.g. "http://host:3142/lxd/<remote>/...".
const DefaultBasePath = "/lxd"

// IndexPath is the protocol's fixed path, relative to a mirror's root, for
// the top-level stream index — the one document every simplestreams
// client fetches first.
const IndexPath = "streams/v1/index.json"

// StreamIndexEntry is one content-id's entry in a StreamIndex: where to
// find that content-id's product catalog, and (when the server publishes
// one) that catalog file's own SHA256 — an opportunistic integrity check,
// used the same way apt's InRelease trust root is: verified when a hash
// happens to be known, never treated as load-bearing since nothing
// verifies the index.json itself. See docs/design/lxd.md §17.3.
type StreamIndexEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256,omitempty"`
}

// StreamIndex is the parsed form of streams/v1/index.json: a map from
// content-id to where its product catalog lives.
type StreamIndex struct {
	Index map[string]StreamIndexEntry `json:"index"`
}

// ExpectedSHA256 returns the SHA256 the index declares for the product
// catalog at reqPath (matched against every entry's Path, not looked up
// by content-id — a caller resolving a request path has no content-id
// handy), if the index carries one. Both sides of the comparison are
// path.Clean-normalized first, so a non-canonical form in either the
// index's own JSON or the caller's request path (e.g. a redundant "./")
// doesn't defeat an otherwise-matching entry.
func (si StreamIndex) ExpectedSHA256(reqPath string) (hex string, ok bool) {
	reqPath = path.Clean(reqPath)

	for _, entry := range si.Index {
		if path.Clean(entry.Path) == reqPath && entry.SHA256 != "" {
			return entry.SHA256, true
		}
	}

	return "", false
}

// Item is one file entry within a product version: a blob (root
// filesystem squashfs image, metadata tarball, VM disk image, ...)
// identified by its mirror-relative Path, with the SHA256/Size needed to
// verify and cache it. FType names the file's role in the product
// (protocol-defined strings like "root.squashfs", "lxd.tar.xz",
// "disk-kvm.img") — carried through for diagnostics, not otherwise
// interpreted.
type Item struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	FType  string `json:"ftype"`
}

// Version is one product version's set of files.
type Version struct {
	Items map[string]Item `json:"items"`
}

// Product is one product's set of versions (e.g. one Ubuntu release's
// daily builds, keyed by build serial).
type Product struct {
	Versions map[string]Version `json:"versions"`
}

// ProductCatalog is the parsed form of a product-catalog document (e.g.
// streams/v1/images.json): every product this content-id publishes.
type ProductCatalog struct {
	ContentID string             `json:"content_id"`
	Products  map[string]Product `json:"products"`
}

// FileEntry is one blob file flattened out of a ProductCatalog's nested
// products/versions/items — apt's internal/index.IndexEntry has the same
// role for Packages/Sources stanzas. combined_sha256-style fields (which
// verify a *pair* of split-image files together) are deliberately not
// represented here: each file's own SHA256 is independently sufficient
// for internal/lxdproxy's per-file cache verification, and combined-
// stream integrity remains the client's job — see docs/design/lxd.md §17.2.
type FileEntry struct {
	Path   string
	SHA256 string
	Size   int64
	FType  string
}

// Files flattens every Item across every version of every product in pc
// into one slice, skipping entries with no Path, no SHA256, or a
// non-positive Size — the first two can never be verified against, so
// they're not usable as a cache lookup key at all; the size, once
// admitted, is trusted verbatim as the blob's Content-Length before a
// single byte is fetched (internal/lxdproxy's streaming blob path sends
// it immediately, before the upstream fetch even starts), so a zero or
// negative value — an omitted/malformed "size" field, never a real
// blob's actual size — must not silently pass through as if it were a
// deliberate "unknown size" the client should treat as chunked instead.
func Files(pc ProductCatalog) []FileEntry {
	var out []FileEntry

	for _, product := range pc.Products {
		for _, version := range product.Versions {
			for _, item := range version.Items {
				if item.Path == "" || item.SHA256 == "" || item.Size <= 0 {
					continue
				}

				out = append(out, FileEntry(item))
			}
		}
	}

	return out
}
