// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"encoding/json"
	"testing"
)

func TestIsContent(t *testing.T) {
	cases := []struct {
		kind, key string
		want      bool
	}{
		{TypeApt, "deb.debian.org/debian/pool/main/h/hello/hello_2.10-3_amd64.deb", true},
		{TypeApt, "deb.debian.org/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/0123abcd", true},
		{TypeApt, "deb.debian.org/debian/dists/bookworm/InRelease", false},
		{TypeApt, "deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages.xz", false},
		{TypeGoMod, "golang.org/x/text/@v/v0.3.0.zip", true},
		{TypeGoMod, "golang.org/x/text/@v/v0.3.0.mod", true},
		{TypeGoMod, "github.com/!burnt!sushi/toml/@v/v1.3.2.zip", true},
		{TypeGoMod, "golang.org/x/text/@v/v0.3.0.info", false},
		{TypeGoMod, "golang.org/x/text/@v/list", false},
		{TypeGoMod, "golang.org/x/text/@latest", false},
		{TypeLxd, "images/images/ubuntu/noble/amd64/default/20260801_07:42/rootfs.squashfs", true},
		{TypeLxd, "images/streams/v1/index.json", false},
		{TypeLxd, "images/streams/v1/images.json", false},
		{TypeSnap, "hello", true},
		{TypeSnap, "", true},
		{TypeDocker, "library/debian@sha256:0123", true},
		{"other", "anything", false},
	}

	for _, c := range cases {
		if got := IsContent(c.kind, c.key); got != c.want {
			t.Errorf("IsContent(%q, %q) = %v, want %v", c.kind, c.key, got, c.want)
		}
	}
}

// TestEntry_UnmarshalJSON: "content" is taken as sent, and worked out from
// the key when a pkgproxy before 0.9.0 did not send it.
func TestEntry_UnmarshalJSON(t *testing.T) {
	const data = `[
		{"type":"apt","key":"deb.debian.org/debian/pool/main/h/hello/hello.deb","size-bytes":10,"hits":1,"fetches":1,"bytes-saved":10},
		{"type":"apt","key":"deb.debian.org/debian/dists/bookworm/InRelease","size-bytes":5,"hits":2,"fetches":0,"bytes-saved":10},
		{"type":"apt","key":"deb.debian.org/debian/pool/main/h/hello/hello.deb","content":false}
	]`

	var entries []Entry
	if err := json.Unmarshal([]byte(data), &entries); err != nil {
		t.Fatal(err)
	}

	want := []Entry{
		{Type: TypeApt, Key: "deb.debian.org/debian/pool/main/h/hello/hello.deb", Content: true, SizeBytes: 10, Hits: 1, Fetches: 1, BytesSaved: 10},
		{Type: TypeApt, Key: "deb.debian.org/debian/dists/bookworm/InRelease", SizeBytes: 5, Hits: 2, BytesSaved: 10},
		{Type: TypeApt, Key: "deb.debian.org/debian/pool/main/h/hello/hello.deb"},
	}

	if len(entries) != len(want) {
		t.Fatalf("entries = %+v, want %+v", entries, want)
	}

	for i := range want {
		if entries[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, entries[i], want[i])
		}
	}
}
