// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"encoding/json"
	"testing"
)

// remembered is one call rewriteJSON's remember callback recorded, for
// tests to assert against.
type remembered struct {
	hash     string
	size     int64
	url      string
	name     string
	revision int
}

func rewriteAndCollect(t *testing.T, body string) []remembered {
	t.Helper()

	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("invalid test fixture JSON: %v", err)
	}

	var got []remembered

	rewriteJSON(v, "http://pkgproxy:3142", func(hexHash string, size int64, originURL, name string, revision int) {
		got = append(got, remembered{hash: hexHash, size: size, url: originURL, name: name, revision: revision})
	})

	return got
}

// TestRewriteJSON_RefreshResponse mirrors the real Snap Store API v2
// refresh response shape (see snapproxy_test.go's own inline fixtures):
// "name" sits two levels above "download", "revision" one level above —
// both must still reach the remember callback despite that nesting.
func TestRewriteJSON_RefreshResponse(t *testing.T) {
	body := `{"results":[{"result":"refresh","snap-id":"abc","name":"hello",` +
		`"snap":{"revision":10,"download":{"url":"https://cdn.example/blob","sha3-384":"deadbeef","size":12345}}}]}`

	got := rewriteAndCollect(t, body)

	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1: %+v", len(got), got)
	}

	want := remembered{hash: "deadbeef", size: 12345, url: "https://cdn.example/blob", name: "hello", revision: 10}
	if got[0] != want {
		t.Errorf("got %+v, want %+v", got[0], want)
	}
}

// TestRewriteJSON_MultipleSnapsInOneResponse ensures ambient name/revision
// context from one array element never leaks into a sibling — each
// snap's download must be attributed to its own name/revision, not
// whichever was seen first or last.
func TestRewriteJSON_MultipleSnapsInOneResponse(t *testing.T) {
	body := `{"results":[
		{"name":"alpha","snap":{"revision":1,"download":{"url":"u1","sha3-384":"hash1","size":10}}},
		{"name":"beta","snap":{"revision":2,"download":{"url":"u2","sha3-384":"hash2","size":20}}}
	]}`

	got := rewriteAndCollect(t, body)

	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2: %+v", len(got), got)
	}

	byHash := map[string]remembered{got[0].hash: got[0], got[1].hash: got[1]}

	if byHash["hash1"].name != "alpha" || byHash["hash1"].revision != 1 {
		t.Errorf("hash1 attributed to %+v, want name=alpha revision=1", byHash["hash1"])
	}

	if byHash["hash2"].name != "beta" || byHash["hash2"].revision != 2 {
		t.Errorf("hash2 attributed to %+v, want name=beta revision=2", byHash["hash2"])
	}
}

// TestRewriteJSON_NoNameOrRevision is the degrade-gracefully case: a
// download object with no enclosing name/revision anywhere (as in some of
// snapproxy_test.go's own minimal fixtures) still gets remembered, just
// with a blank/zero name/revision rather than an error.
func TestRewriteJSON_NoNameOrRevision(t *testing.T) {
	body := `{"results":[{"snap":{"download":{"url":"u","sha3-384":"hash1","size":10}}}]}`

	got := rewriteAndCollect(t, body)

	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1: %+v", len(got), got)
	}

	if got[0].name != "" || got[0].revision != 0 {
		t.Errorf("got %+v, want name=\"\" revision=0", got[0])
	}
}

// TestRewriteJSON_InfoEndpointChannelMap mirrors the /v2/snaps/info/{name}
// shape: a single top-level "name", with per-channel "revision"+"download"
// entries nested well below it.
func TestRewriteJSON_InfoEndpointChannelMap(t *testing.T) {
	body := `{"name":"hello-world","channel-map":[
		{"channel":"stable","revision":28,"download":{"url":"u28","sha3-384":"hash28","size":100}},
		{"channel":"edge","revision":30,"download":{"url":"u30","sha3-384":"hash30","size":110}}
	]}`

	got := rewriteAndCollect(t, body)

	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2: %+v", len(got), got)
	}

	for _, r := range got {
		if r.name != "hello-world" {
			t.Errorf("entry %+v: name = %q, want hello-world", r, r.name)
		}
	}
}

// TestRewriteJSON_StillRewritesURLAndDeltas guards against a
// regression in the pre-existing rewrite behavior while adding the
// name/revision propagation above it.
func TestRewriteJSON_StillRewritesURLAndDeltas(t *testing.T) {
	body := `{"download":{"url":"https://cdn.example/blob","sha3-384":"deadbeef","size":1,"deltas":[{"format":"xdelta3","url":"https://cdn.example/delta","sha3-384":"cafe","size":2}]}}`

	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("invalid test fixture JSON: %v", err)
	}

	out := rewriteJSON(v, "http://pkgproxy:3142", func(string, int64, string, string, int) {})

	rewritten, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(rewritten, &decoded); err != nil {
		t.Fatalf("unmarshal rewritten: %v", err)
	}

	download := decoded["download"].(map[string]any)
	if download["url"] != "http://pkgproxy:3142/v2/download/sha3-384/deadbeef" {
		t.Errorf("url = %v, want rewritten download URL", download["url"])
	}

	delta := download["deltas"].([]any)[0].(map[string]any)
	if delta["url"] != "http://pkgproxy:3142/v2/download/sha3-384/cafe" {
		t.Errorf("delta url = %v, want rewritten download URL", delta["url"])
	}
}
