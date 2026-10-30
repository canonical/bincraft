// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package simplestreams

import (
	"strings"
	"testing"
)

func TestParseStreamIndex(t *testing.T) {
	const doc = `{
		"format": "index:1.0",
		"index": {
			"images.lxd.canonical.com:images": {
				"path": "streams/v1/images.json",
				"sha256": "deadbeef",
				"datatype": "image-downloads"
			}
		}
	}`

	si, err := ParseStreamIndex(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("ParseStreamIndex: %v", err)
	}

	entry, ok := si.Index["images.lxd.canonical.com:images"]
	if !ok {
		t.Fatalf("missing expected content-id entry")
	}

	if entry.Path != "streams/v1/images.json" || entry.SHA256 != "deadbeef" {
		t.Errorf("entry = %+v, want path streams/v1/images.json sha256 deadbeef", entry)
	}

	if hex, ok := si.ExpectedSHA256("streams/v1/images.json"); !ok || hex != "deadbeef" {
		t.Errorf("ExpectedSHA256 = %q, %v, want deadbeef, true", hex, ok)
	}

	if _, ok := si.ExpectedSHA256("streams/v1/other.json"); ok {
		t.Errorf("ExpectedSHA256 for unknown path: ok = true, want false")
	}
}

func TestParseStreamIndex_NoSHA256(t *testing.T) {
	const doc = `{"index": {"x": {"path": "streams/v1/x.json"}}}`

	si, err := ParseStreamIndex(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("ParseStreamIndex: %v", err)
	}

	if _, ok := si.ExpectedSHA256("streams/v1/x.json"); ok {
		t.Errorf("ExpectedSHA256: ok = true for an entry with no sha256, want false")
	}
}

// TestStreamIndex_ExpectedSHA256_NonCanonicalPath guards a real bug
// found by code review: ExpectedSHA256 must normalize both the index
// entry's own path and the caller's request path before comparing, so a
// non-canonical form on either side (e.g. a redundant "./") doesn't
// defeat an otherwise-matching entry.
func TestStreamIndex_ExpectedSHA256_NonCanonicalPath(t *testing.T) {
	si := StreamIndex{Index: map[string]StreamIndexEntry{
		"x": {Path: "streams/./v1/images.json", SHA256: "deadbeef"},
	}}

	if hex, ok := si.ExpectedSHA256("streams/v1/images.json"); !ok || hex != "deadbeef" {
		t.Errorf("ExpectedSHA256 for the normalized request path = %q, %v, want deadbeef, true", hex, ok)
	}

	si2 := StreamIndex{Index: map[string]StreamIndexEntry{
		"x": {Path: "streams/v1/images.json", SHA256: "cafef00d"},
	}}

	if hex, ok := si2.ExpectedSHA256("streams/./v1/images.json"); !ok || hex != "cafef00d" {
		t.Errorf("ExpectedSHA256 for a non-canonical request path = %q, %v, want cafef00d, true", hex, ok)
	}
}

func TestParseStreamIndex_Malformed(t *testing.T) {
	if _, err := ParseStreamIndex(strings.NewReader("not json")); err == nil {
		t.Fatal("ParseStreamIndex: want error for malformed JSON")
	}
}

func TestParseProductCatalog(t *testing.T) {
	const doc = `{
		"content_id": "images.lxd.canonical.com:images",
		"products": {
			"alpine:edge:amd64:default": {
				"versions": {
					"20260101_1234": {
						"items": {
							"root.squashfs": {
								"path": "images/alpine/edge/amd64/default/20260101_1234/rootfs.squashfs",
								"sha256": "aaaa",
								"size": 12345,
								"ftype": "root.squashfs"
							},
							"lxd.tar.xz": {
								"path": "images/alpine/edge/amd64/default/20260101_1234/lxd.tar.xz",
								"sha256": "bbbb",
								"size": 678,
								"ftype": "lxd.tar.xz"
							}
						}
					}
				}
			}
		}
	}`

	pc, err := ParseProductCatalog(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("ParseProductCatalog: %v", err)
	}

	if pc.ContentID != "images.lxd.canonical.com:images" {
		t.Errorf("ContentID = %q", pc.ContentID)
	}

	files := Files(pc)
	if len(files) != 2 {
		t.Fatalf("Files: got %d entries, want 2: %+v", len(files), files)
	}

	byPath := map[string]FileEntry{}
	for _, f := range files {
		byPath[f.Path] = f
	}

	rootfs, ok := byPath["images/alpine/edge/amd64/default/20260101_1234/rootfs.squashfs"]
	if !ok {
		t.Fatalf("missing rootfs entry: %+v", files)
	}

	if rootfs.SHA256 != "aaaa" || rootfs.Size != 12345 || rootfs.FType != "root.squashfs" {
		t.Errorf("rootfs entry = %+v", rootfs)
	}
}

func TestParseProductCatalog_SkipsIncompleteItems(t *testing.T) {
	const doc = `{
		"content_id": "x",
		"products": {
			"p": {
				"versions": {
					"v": {
						"items": {
							"no-hash": {"path": "images/p/v/no-hash.bin", "size": 1},
							"no-path": {"sha256": "cccc", "size": 1},
							"zero-size": {"path": "images/p/v/zero-size.bin", "sha256": "eeee", "size": 0},
							"no-size": {"path": "images/p/v/no-size.bin", "sha256": "ffff"},
							"complete": {"path": "images/p/v/complete.bin", "sha256": "dddd", "size": 2}
						}
					}
				}
			}
		}
	}`

	pc, err := ParseProductCatalog(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("ParseProductCatalog: %v", err)
	}

	files := Files(pc)
	if len(files) != 1 {
		t.Fatalf("Files: got %d entries, want 1 (incomplete/zero-or-missing-size items skipped): %+v", len(files), files)
	}

	if files[0].Path != "images/p/v/complete.bin" {
		t.Errorf("Files[0].Path = %q", files[0].Path)
	}
}

func TestParseProductCatalog_Malformed(t *testing.T) {
	if _, err := ParseProductCatalog(strings.NewReader("{")); err == nil {
		t.Fatal("ParseProductCatalog: want error for malformed JSON")
	}
}

func TestParseProductCatalog_MalformedSize(t *testing.T) {
	const doc = `{"content_id": "x", "products": {"p": {"versions": {"v": {"items": {"i": {"path": "a", "sha256": "b", "size": "not-a-number"}}}}}}}`

	if _, err := ParseProductCatalog(strings.NewReader(doc)); err == nil {
		t.Fatal("ParseProductCatalog: want error for a malformed size field")
	}
}
