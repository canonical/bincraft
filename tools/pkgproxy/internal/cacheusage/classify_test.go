// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package cacheusage

import (
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/stats"
)

func TestClassify(t *testing.T) {
	names := Names{
		Snaps: map[string]stats.SnapName{
			"aaaaaaaaaaaaaaaaaaaa": {Name: "core24", Revision: 888},
			"bbbbbbbbbbbbbbbbbbbb": {Name: "hello"},
		},
		DockerRepos: map[string]string{"cccccccccccccccccccc": "library/debian"},
	}

	for _, tc := range []struct {
		kind, key   string
		group, leaf name
	}{
		{stats.TypeApt, "deb.debian.org/debian/pool/main/h/hello/hello_2.10-3_amd64.deb", name{Name: "deb.debian.org/debian"}, name{Name: "hello"}},
		{stats.TypeApt, "archive.ubuntu.com/ubuntu/dists/noble/InRelease", name{Name: "archive.ubuntu.com/ubuntu"}, name{Label: LabelIndexes}},
		{stats.TypeApt, "example.org/repo/pool/x.deb", name{Name: "example.org/repo"}, name{Name: "x.deb"}},
		{stats.TypeApt, "example.org/odd/file", name{Name: "example.org"}, name{Name: "file"}},
		{stats.TypeSnap, "sha3-384/aaaaaaaaaaaaaaaaaaaa", name{Name: "core24"}, name{Name: "888"}},
		{stats.TypeSnap, "sha3-384/bbbbbbbbbbbbbbbbbbbb", name{Name: "hello"}, name{Name: "bbbbbbbbbbbb"}},
		{stats.TypeSnap, "sha3-384/dddddddddddddddddddd", name{Label: LabelUnknownSnap}, name{Name: "dddddddddddd"}},
		{stats.TypeSnap, "info/hello?abc", name{Label: LabelSnapMetadata}, name{Name: "info"}},
		{stats.TypeSnap, "pending/sha3-384/aaaa", name{Label: LabelSnapMetadata}, name{Name: "pending"}},
		{stats.TypeGoMod, "golang.org/x/text/@v/v0.3.0.zip", name{Name: "golang.org/x/text"}, name{Name: "v0.3.0"}},
		{stats.TypeGoMod, "golang.org/x/text/@v/v0.3.0.mod", name{Name: "golang.org/x/text"}, name{Name: "v0.3.0"}},
		{stats.TypeGoMod, "github.com/!burnt!sushi/toml/@v/v1.0.0.info", name{Name: "github.com/BurntSushi/toml"}, name{Name: "v1.0.0"}},
		{stats.TypeGoMod, "golang.org/x/text/@v/list", name{Name: "golang.org/x/text"}, name{Name: "list"}},
		{stats.TypeGoMod, "golang.org/x/text/@latest", name{Name: "golang.org/x/text"}, name{Name: "@latest"}},
		{stats.TypeLxd, "ubuntu/images/ubuntu/noble/amd64/default/20241010_07:42/rootfs.squashfs", name{Name: "ubuntu/images/ubuntu/noble/amd64/default"}, name{Name: "20241010_07:42"}},
		{stats.TypeLxd, "ubuntu/streams/v1/index.json", name{Name: "ubuntu/streams"}, name{Name: "v1"}},
		{stats.TypeLxd, "ubuntu/x", name{Name: "ubuntu"}, name{Name: "x"}},
		{stats.TypeDocker, "blobs/sha256/cccccccccccccccccccc", name{Name: "library/debian"}, name{Name: "sha256:cccccccccccc"}},
		{stats.TypeDocker, "blobs/sha256/eeee", name{Label: LabelUnknownRepo}, name{Name: "sha256:eeee"}},
		{stats.TypeDocker, "tags/library/debian/_/latest/any", name{Label: LabelRegistryMetadata}, name{Name: "tags"}},
		{stats.TypeDocker, "manifests/sha256/ffff", name{Label: LabelRegistryMetadata}, name{Name: "manifests"}},
		{KindOther, "anything", name{Label: LabelOther}, name{}},
	} {
		group, leaf := classify(tc.kind, tc.key, names)
		if group != tc.group || leaf != tc.leaf {
			t.Errorf("classify(%s, %q) = %+v, %+v; want %+v, %+v", tc.kind, tc.key, group, leaf, tc.group, tc.leaf)
		}
	}
}

func TestSplitPath(t *testing.T) {
	for _, tc := range []struct{ rel, kind, key string }{
		{"apt/objects/deb.debian.org/debian/dists/sid/Release", stats.TypeApt, "deb.debian.org/debian/dists/sid/Release"},
		{"apt/objects/deb.debian.org/debian/dists/sid/Release.meta.json", stats.TypeApt, "deb.debian.org/debian/dists/sid/Release"},
		{"go/objects/golang.org/x/text/@v/list", stats.TypeGoMod, "golang.org/x/text/@v/list"},
		{"apt/tmp/obj-1234", KindOther, ""},
		{"go/sumdb/tile", KindOther, ""},
		{"lxd/tls/cert.pem", KindOther, ""},
		{"stats.json", KindOther, ""},
		{"unknown/objects/x", KindOther, ""},
	} {
		kind, key := splitPath(tc.rel)
		if kind != tc.kind || key != tc.key {
			t.Errorf("splitPath(%q) = %q, %q; want %q, %q", tc.rel, kind, key, tc.kind, tc.key)
		}
	}
}

func TestLxdShortName(t *testing.T) {
	for _, tc := range []struct{ group, want string }{
		{"pkgproxy-ubuntu/server/releases/noble", "pkgproxy-ubuntu noble"},
		{"craft-com.ubuntu.cloud-buildd/buildd/releases/noble", "craft-com.ubuntu.cloud-buildd noble"},
		{"pkgproxy-images/images/debian/trixie/amd64/default", "pkgproxy-images debian trixie"},
		{"ubuntu-daily/server/daily/plucky", "ubuntu-daily plucky"},
		{"ubuntu/streams", "ubuntu streams"},
		{"ubuntu", "ubuntu"},
	} {
		if got := LxdShortName(tc.group); got != tc.want {
			t.Errorf("LxdShortName(%q) = %q, want %q", tc.group, got, tc.want)
		}
	}
}
