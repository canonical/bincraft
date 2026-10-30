// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package apt

import (
	"os"
	"testing"
)

func TestParsePackagesIndex_Debian(t *testing.T) {
	f, err := os.Open("../../testdata/apt/debian/packages-snippet.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	entries, err := ParsePackagesIndex(f)
	if err != nil {
		t.Fatalf("ParsePackagesIndex: %v", err)
	}

	if len(entries) != 25 {
		t.Fatalf("got %d entries, want 25", len(entries))
	}

	var ad *IndexEntry

	for i := range entries {
		if entries[i].Filename == "pool/main/0/0ad/0ad_0.0.26-3_amd64.deb" {
			ad = &entries[i]
		}
	}

	if ad == nil {
		t.Fatalf("0ad entry not found")
	}

	if ad.Size != 7891488 {
		t.Errorf("Size = %d, want 7891488", ad.Size)
	}

	strongest, ok := Strongest(ad.Hashes)
	if !ok {
		t.Fatalf("no hashes for 0ad")
	}

	if strongest.Algo != "SHA256" {
		t.Errorf("strongest algo = %q, want SHA256", strongest.Algo)
	}

	if strongest.Hex != "3a2118df47bf3f04285649f0455c2fc6fe2dc7f0b237073038aa00af41f0d5f2" {
		t.Errorf("strongest hex = %q", strongest.Hex)
	}
	// Debian's Packages file only carries MD5sum + SHA256 for this entry.
	if len(ad.Hashes) != 2 {
		t.Errorf("got %d hashes, want 2", len(ad.Hashes))
	}
}

func TestParsePackagesIndex_Ubuntu(t *testing.T) {
	f, err := os.Open("../../testdata/apt/ubuntu/packages-snippet.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	entries, err := ParsePackagesIndex(f)
	if err != nil {
		t.Fatalf("ParsePackagesIndex: %v", err)
	}

	if len(entries) != 12 {
		t.Fatalf("got %d entries, want 12", len(entries))
	}

	acc := entries[0]
	if acc.Filename != "pool/main/a/accountsservice/accountsservice_23.13.9-2ubuntu6_amd64.deb" {
		t.Fatalf("unexpected first entry: %+v", acc)
	}
	// Ubuntu's Packages file carries all four hash algorithms.
	if len(acc.Hashes) != 4 {
		t.Fatalf("got %d hashes, want 4 (MD5Sum, SHA1, SHA256, SHA512)", len(acc.Hashes))
	}

	strongest, _ := Strongest(acc.Hashes)
	if strongest.Algo != "SHA512" {
		t.Errorf("strongest algo = %q, want SHA512", strongest.Algo)
	}
}

func TestParseSourcesIndex_Debian(t *testing.T) {
	f, err := os.Open("../../testdata/apt/debian/sources-snippet.txt")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	entries, err := ParseSourcesIndex(f)
	if err != nil {
		t.Fatalf("ParseSourcesIndex: %v", err)
	}

	if len(entries) == 0 {
		t.Fatalf("got 0 entries")
	}

	var dsc *IndexEntry

	for i := range entries {
		if entries[i].Filename == "pool/main/0/0ad/0ad_0.0.26-3.dsc" {
			dsc = &entries[i]
		}
	}

	if dsc == nil {
		t.Fatalf("0ad .dsc entry not found among %d entries", len(entries))
	}

	if dsc.Size != 2565 {
		t.Errorf("Size = %d, want 2565", dsc.Size)
	}
	// The .dsc file appears in both "Files" (MD5) and "Checksums-Sha256".
	if len(dsc.Hashes) != 2 {
		t.Fatalf("got %d hashes, want 2", len(dsc.Hashes))
	}

	strongest, _ := Strongest(dsc.Hashes)
	if strongest.Algo != "SHA256" {
		t.Errorf("strongest algo = %q, want SHA256", strongest.Algo)
	}

	if strongest.Hex != "c2d4b91d9d20a27b4989495d3b370635e79e2f7a4ed1f9031abc89e9c1d50952" {
		t.Errorf("strongest hex = %q", strongest.Hex)
	}

	// The large upstream tarball should also be present, under the same
	// Directory prefix.
	var orig *IndexEntry

	for i := range entries {
		if entries[i].Filename == "pool/main/0/0ad/0ad_0.0.26.orig.tar.gz" {
			orig = &entries[i]
		}
	}

	if orig == nil {
		t.Fatalf("0ad orig tarball entry not found")
	}

	if orig.Size != 78065537 {
		t.Errorf("Size = %d, want 78065537", orig.Size)
	}
}
