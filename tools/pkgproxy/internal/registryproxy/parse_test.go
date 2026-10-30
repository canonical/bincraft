// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"strings"
	"testing"
)

const testHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestParsePath(t *testing.T) {
	for _, tc := range []struct {
		path string
		want request
		ok   bool
	}{
		{"/v2/", request{kind: kindPing}, true},
		{"/v2", request{kind: kindPing}, true},
		{"/v2/library/ubuntu/manifests/latest", request{kindManifest, "library/ubuntu", "latest"}, true},
		{"/v2/library/ubuntu/manifests/sha256:" + testHex, request{kindManifest, "library/ubuntu", "sha256:" + testHex}, true},
		{"/v2/a/b/c/blobs/sha256:" + testHex, request{kindBlob, "a/b/c", "sha256:" + testHex}, true},
		{"/v2/library/hello-world/referrers/sha256:" + testHex, request{kindReferrers, "library/hello-world", "sha256:" + testHex}, true},
		{"/v2/x/referrers/latest", request{}, false},
		// A repository may itself contain a "blobs" component.
		{"/v2/blobs/x/manifests/v1.2-rc_1", request{kindManifest, "blobs/x", "v1.2-rc_1"}, true},
		// Snap store paths share the prefix but must not match.
		{"/v2/snaps/info/hello", request{}, false},
		{"/v2/download/sha3-384/abc", request{}, false},
		{"/v2/assertions/snap-declaration/16/xyz", request{}, false},
		{"/v2/snaps/find", request{}, false},
		// Invalid names, tags and digests.
		{"/v2/Library/ubuntu/manifests/latest", request{}, false},
		{"/v2/../etc/manifests/latest", request{}, false},
		{"/v2//manifests/latest", request{}, false},
		{"/v2/x/manifests/.bad", request{}, false},
		{"/v2/x/manifests/" + strings.Repeat("a", 129), request{}, false},
		{"/v2/x/manifests/sha256:short", request{}, false},
		{"/v2/x/blobs/latest", request{}, false},
		{"/v2/x/blobs/sha512:" + testHex, request{}, false},
		{"/v2/x/blobs/uploads/", request{}, false},
		{"/v2/x/tags/list", request{}, false},
		{"/v3/x/manifests/latest", request{}, false},
		{"/", request{}, false},
	} {
		got, ok := parsePath(tc.path)
		if ok != tc.ok || got != tc.want {
			t.Errorf("parsePath(%q) = %+v, %v; want %+v, %v", tc.path, got, ok, tc.want, tc.ok)
		}

		if Matches(tc.path) != tc.ok {
			t.Errorf("Matches(%q) = %v, want %v", tc.path, !tc.ok, tc.ok)
		}
	}
}
