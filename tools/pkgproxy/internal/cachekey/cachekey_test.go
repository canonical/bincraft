// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package cachekey

import (
	"net/url"
	"testing"
)

// Test URLs mirror real request shapes seen against deb.debian.org and
// archive.ubuntu.com (per docs/design/apt.md §2.2 and the archives' actual
// layout, as fetched during development).
func TestResolve(t *testing.T) {
	cases := []struct {
		name            string
		rawURL          string
		wantKey         string
		wantArchivePath string
		wantArchiveID   string
		wantPolicy      Policy
	}{
		{
			name:            "debian pool file",
			rawURL:          "http://deb.debian.org/debian/pool/main/a/apt/apt_2.6.1_amd64.deb",
			wantKey:         "deb.debian.org/debian/pool/main/a/apt/apt_2.6.1_amd64.deb",
			wantArchivePath: "pool/main/a/apt/apt_2.6.1_amd64.deb",
			wantArchiveID:   "deb.debian.org/debian",
			wantPolicy:      PolicyImmutable,
		},
		{
			name:            "debian Release",
			rawURL:          "http://deb.debian.org/debian/dists/bookworm/Release",
			wantKey:         "deb.debian.org/debian/dists/bookworm/Release",
			wantArchivePath: "dists/bookworm/Release",
			wantArchiveID:   "deb.debian.org/debian",
			wantPolicy:      PolicyRevalidate,
		},
		{
			name:            "debian Packages.xz",
			rawURL:          "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages.xz",
			wantKey:         "deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages.xz",
			wantArchivePath: "dists/bookworm/main/binary-amd64/Packages.xz",
			wantArchiveID:   "deb.debian.org/debian",
			wantPolicy:      PolicyRevalidate,
		},
		{
			name:            "debian by-hash index",
			rawURL:          "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/9e0b5aabb2465b3d2e7a7fe27f9913846277833f7a2826e7767acccff5b588c5",
			wantKey:         "deb.debian.org/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/9e0b5aabb2465b3d2e7a7fe27f9913846277833f7a2826e7767acccff5b588c5",
			wantArchivePath: "dists/bookworm/main/binary-amd64/by-hash/SHA256/9e0b5aabb2465b3d2e7a7fe27f9913846277833f7a2826e7767acccff5b588c5",
			wantArchiveID:   "deb.debian.org/debian",
			wantPolicy:      PolicyImmutable,
		},
		{
			name:            "ubuntu pool file, different mirror host",
			rawURL:          "http://archive.ubuntu.com/ubuntu/pool/main/a/apt/apt_2.7.14build2_amd64.deb",
			wantKey:         "archive.ubuntu.com/ubuntu/pool/main/a/apt/apt_2.7.14build2_amd64.deb",
			wantArchivePath: "pool/main/a/apt/apt_2.7.14build2_amd64.deb",
			wantArchiveID:   "archive.ubuntu.com/ubuntu",
			wantPolicy:      PolicyImmutable,
		},
		{
			name:            "regional ubuntu mirror is a distinct archive (no alias table in v1)",
			rawURL:          "http://pl.archive.ubuntu.com/ubuntu/pool/main/a/apt/apt_2.7.14build2_amd64.deb",
			wantKey:         "pl.archive.ubuntu.com/ubuntu/pool/main/a/apt/apt_2.7.14build2_amd64.deb",
			wantArchivePath: "pool/main/a/apt/apt_2.7.14build2_amd64.deb",
			wantArchiveID:   "pl.archive.ubuntu.com/ubuntu",
			wantPolicy:      PolicyImmutable,
		},
		{
			name:            "neon unstable edition keeps its prefix",
			rawURL:          "http://origin.archive.neon.kde.org/unstable/dists/resolute/InRelease",
			wantKey:         "origin.archive.neon.kde.org/unstable/dists/resolute/InRelease",
			wantArchivePath: "dists/resolute/InRelease",
			wantArchiveID:   "origin.archive.neon.kde.org/unstable",
			wantPolicy:      PolicyRevalidate,
		},
		{
			name:            "neon release edition is a different key",
			rawURL:          "http://origin.archive.neon.kde.org/release/dists/resolute/InRelease",
			wantKey:         "origin.archive.neon.kde.org/release/dists/resolute/InRelease",
			wantArchivePath: "dists/resolute/InRelease",
			wantArchiveID:   "origin.archive.neon.kde.org/release",
			wantPolicy:      PolicyRevalidate,
		},
		{
			name:            "neon pool shares the edition prefix with its dists",
			rawURL:          "http://origin.archive.neon.kde.org/unstable/pool/main/a/foo/foo_1_amd64.deb",
			wantKey:         "origin.archive.neon.kde.org/unstable/pool/main/a/foo/foo_1_amd64.deb",
			wantArchivePath: "pool/main/a/foo/foo_1_amd64.deb",
			wantArchiveID:   "origin.archive.neon.kde.org/unstable",
			wantPolicy:      PolicyImmutable,
		},
		{
			name:            "debian-security is not debian",
			rawURL:          "http://deb.debian.org/debian-security/dists/bookworm-security/InRelease",
			wantKey:         "deb.debian.org/debian-security/dists/bookworm-security/InRelease",
			wantArchivePath: "dists/bookworm-security/InRelease",
			wantArchiveID:   "deb.debian.org/debian-security",
			wantPolicy:      PolicyRevalidate,
		},
		{
			name:            "empty path segments collapse",
			rawURL:          "http://deb.debian.org//debian//dists/bookworm/Release",
			wantKey:         "deb.debian.org/debian/dists/bookworm/Release",
			wantArchivePath: "dists/bookworm/Release",
			wantArchiveID:   "deb.debian.org/debian",
			wantPolicy:      PolicyRevalidate,
		},
		{
			name:            "archive at the host root has no prefix",
			rawURL:          "http://mirror.example/dists/stable/Release",
			wantKey:         "mirror.example/dists/stable/Release",
			wantArchivePath: "dists/stable/Release",
			wantArchiveID:   "mirror.example",
			wantPolicy:      PolicyRevalidate,
		},
		{
			name:            "multi-segment prefix",
			rawURL:          "http://mirror.example/pub/linux/debian/dists/stable/Release",
			wantKey:         "mirror.example/pub/linux/debian/dists/stable/Release",
			wantArchivePath: "dists/stable/Release",
			wantArchiveID:   "mirror.example/pub/linux/debian",
			wantPolicy:      PolicyRevalidate,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u, err := url.Parse(c.rawURL)
			if err != nil {
				t.Fatal(err)
			}

			var r PathResolver

			got, err := r.Resolve(u)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}

			if got.Key != c.wantKey {
				t.Errorf("Key = %q, want %q", got.Key, c.wantKey)
			}

			if got.ArchivePath != c.wantArchivePath {
				t.Errorf("ArchivePath = %q, want %q", got.ArchivePath, c.wantArchivePath)
			}

			if got.ArchiveID != c.wantArchiveID {
				t.Errorf("ArchiveID = %q, want %q", got.ArchiveID, c.wantArchiveID)
			}

			if got.Policy != c.wantPolicy {
				t.Errorf("Policy = %v, want %v", got.Policy, c.wantPolicy)
			}

			if got.OriginURL != c.rawURL {
				t.Errorf("OriginURL = %q, want %q", got.OriginURL, c.rawURL)
			}
		})
	}
}

// TestResolve_ByHashKnownHash confirms a by-hash request's expected hash
// is derived straight from the URL (docs/design/apt.md §4.2: "the hash is
// literally in the URL"), not from index.Lookup — which never has an
// entry keyed by a by-hash path, since Release lists paths like
// "main/binary-amd64/Packages.xz", not "main/binary-amd64/by-hash/...".
// Without this, every real by-hash fetch (which is how apt actually
// fetches Packages/Sources indices when Acquire-By-Hash is enabled, as
// confirmed against real Debian/Ubuntu archives) would go unverified.
func TestResolve_ByHashKnownHash(t *testing.T) {
	u, err := url.Parse("http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/9E0B5AABB2465B3D2E7A7FE27F9913846277833F7A2826E7767ACCCFF5B588C5")
	if err != nil {
		t.Fatal(err)
	}

	var r PathResolver

	got, err := r.Resolve(u)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if !got.HasKnownHash {
		t.Fatal("expected HasKnownHash = true for a by-hash request")
	}

	if got.KnownHash.Algo != "SHA256" {
		t.Errorf("KnownHash.Algo = %q, want SHA256", got.KnownHash.Algo)
	}

	if got.KnownHash.Hex != "9e0b5aabb2465b3d2e7a7fe27f9913846277833f7a2826e7767acccff5b588c5" {
		t.Errorf("KnownHash.Hex = %q (should be lowercased)", got.KnownHash.Hex)
	}
}

func TestResolve_NonByHashHasNoKnownHash(t *testing.T) {
	u, err := url.Parse("http://deb.debian.org/debian/pool/main/a/apt/apt_2.6.1_amd64.deb")
	if err != nil {
		t.Fatal(err)
	}

	var r PathResolver

	got, err := r.Resolve(u)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if got.HasKnownHash {
		t.Errorf("HasKnownHash = true for a plain pool path, want false (its hash comes from index.Lookup instead)")
	}
}

func TestResolve_Passthrough(t *testing.T) {
	u, err := url.Parse("http://deb.debian.org/robots.txt")
	if err != nil {
		t.Fatal(err)
	}

	var r PathResolver

	got, err := r.Resolve(u)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if got.Policy != PolicyPassthroughOnly {
		t.Errorf("Policy = %v, want PolicyPassthroughOnly", got.Policy)
	}

	if got.OriginURL != u.String() {
		t.Errorf("OriginURL = %q, want %q", got.OriginURL, u.String())
	}
}

func TestResolve_NoHost(t *testing.T) {
	u, err := url.Parse("/debian/pool/main/a/apt/apt.deb")
	if err != nil {
		t.Fatal(err)
	}

	var r PathResolver
	if _, err := r.Resolve(u); err == nil {
		t.Fatal("expected error for relative-form request URL")
	}
}

// TestKeyPolicy: the policy of a cached key is the one Resolve gave the
// request that named it.
func TestKeyPolicy(t *testing.T) {
	for _, raw := range []string{
		"http://deb.debian.org/debian/pool/main/a/apt/apt_2.6.1_amd64.deb",
		"http://deb.debian.org/debian/dists/bookworm/InRelease",
		"http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages.xz",
		"http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/0123abcd",
		"http://archive.ubuntu.com/ubuntu/pool/main/a/apt/apt_2.7.14_amd64.deb",
		"http://origin.archive.neon.kde.org/unstable/dists/noble/Release",
		"http://pool/debian/dists/bookworm/Release",
		"http://dists/debian/pool/main/a/apt/apt.deb",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}

		res, err := PathResolver{}.Resolve(u)
		if err != nil {
			t.Fatal(err)
		}

		if got := KeyPolicy(res.Key); got != res.Policy {
			t.Errorf("KeyPolicy(%q) = %v, want %v", res.Key, got, res.Policy)
		}
	}
}
