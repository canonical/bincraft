// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"maps"
	"path/filepath"
	"testing"
)

func TestSnapNames(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatal(err)
	}

	r.RecordSnapBlobServe("aaa", 10, 10, false)
	r.AssociateSnap("aaa", "core24", 42)
	r.RecordSnapBlobServe("bbb", 10, 10, false)

	want := map[string]SnapName{"aaa": {Name: "core24", Revision: 42}}
	if got := r.SnapNames(); !maps.Equal(got, want) {
		t.Errorf("SnapNames() = %v, want %v", got, want)
	}
}

func TestDockerRepos(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatal(err)
	}

	r.RecordDockerServe("library/debian@sha256:aaa", 10, 10, false)
	r.RecordDockerServe("library/ubuntu@sha256:aaa", 10, 10, false)
	r.RecordDockerServe("library/ubuntu@sha256:aaa", 10, 10, true)
	r.RecordDockerServe("library/b@sha256:bbb", 10, 10, false)
	r.RecordDockerServe("library/a@sha256:bbb", 10, 10, false)
	r.RecordDockerServe("malformed", 10, 10, false)

	want := map[string]string{"aaa": "library/ubuntu", "bbb": "library/a"}
	if got := r.DockerRepos(); !maps.Equal(got, want) {
		t.Errorf("DockerRepos() = %v, want %v", got, want)
	}
}

func TestBytesSaved(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "stats.json"), nil)
	if err != nil {
		t.Fatal(err)
	}

	r.RecordAptServe("deb.debian.org/debian/pool/main/a/a.deb", 100, 100, false)
	r.RecordAptServe("deb.debian.org/debian/pool/main/a/a.deb", 100, 100, true)
	r.RecordAptServe("deb.debian.org/debian/pool/main/b/b.deb", 50, 50, true)
	r.RecordAptServe("deb.debian.org/debian/dists/bookworm/InRelease", 30, 30, true)
	r.RecordGoServe("example.com/m/@v/v1.0.0.zip", 1000, 1000, false)
	r.RecordGoServe("example.com/m/@v/list", 5, 5, true)
	r.RecordLxdServe("images/streams/v1/index.json", 2, 2, true)
	r.RecordSnapBlobServe("h", 7, 7, true)
	r.RecordSnapBlobServe("h", 7, 7, true)

	want := map[string]int64{TypeApt: 150, TypeSnap: 14}
	if got := r.BytesSaved(); !maps.Equal(got, want) {
		t.Errorf("BytesSaved() = %v, want %v", got, want)
	}

	if got := r.MetadataServed(); got != 37 {
		t.Errorf("MetadataServed() = %d, want 37", got)
	}
}

func TestNamesOfNilRecorder(t *testing.T) {
	var r *Recorder

	if r.SnapNames() != nil || r.DockerRepos() != nil || r.BytesSaved() != nil || r.MetadataServed() != 0 {
		t.Error("a nil Recorder returned something")
	}
}
