// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package gomod

import (
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		path     string
		want     Request
		wantErr  bool
		wantErrF string
	}{
		{
			path: "golang.org/x/mod/@v/list",
			want: Request{
				Module:   "golang.org/x/mod",
				Endpoint: EndpointList,
				Key:      "golang.org/x/mod/@v/list",
			},
		},
		{
			path: "/golang.org/x/mod/@v/list",
			want: Request{
				Module:   "golang.org/x/mod",
				Endpoint: EndpointList,
				Key:      "golang.org/x/mod/@v/list",
			},
		},
		{
			path: "example.com/m/@latest",
			want: Request{
				Module:   "example.com/m",
				Endpoint: EndpointLatest,
				Key:      "example.com/m/@latest",
			},
		},
		{
			// Protocol case-encoding: uppercase letters arrive as "!"
			// followed by the lowercase form.
			path: "rsc.io/!andrew/quic/@v/v1.0.0.info",
			want: Request{
				Module:   "rsc.io/Andrew/quic",
				Version:  "v1.0.0",
				Endpoint: EndpointInfo,
				Key:      "rsc.io/!andrew/quic/@v/v1.0.0.info",
			},
		},
		{
			path: "gopkg.in/yaml.v2/@v/v2.2.0.mod",
			want: Request{
				Module:   "gopkg.in/yaml.v2",
				Version:  "v2.2.0",
				Endpoint: EndpointMod,
				Key:      "gopkg.in/yaml.v2/@v/v2.2.0.mod",
			},
		},
		{
			path: "example.com/m/@v/v0.0.0-20191109021931-daa7c04131f5.zip",
			want: Request{
				Module:   "example.com/m",
				Version:  "v0.0.0-20191109021931-daa7c04131f5",
				Endpoint: EndpointZip,
				Key:      "example.com/m/@v/v0.0.0-20191109021931-daa7c04131f5.zip",
			},
		},
		{
			// Major version suffix must be consistent with the version.
			path: "example.com/m/v2/@v/v2.1.0.zip",
			want: Request{
				Module:   "example.com/m/v2",
				Version:  "v2.1.0",
				Endpoint: EndpointZip,
				Key:      "example.com/m/v2/@v/v2.1.0.zip",
			},
		},
		{
			// +incompatible is valid build metadata on a version.
			path: "example.com/m/@v/v2.0.0+incompatible.zip",
			want: Request{
				Module:   "example.com/m",
				Version:  "v2.0.0+incompatible",
				Endpoint: EndpointZip,
				Key:      "example.com/m/@v/v2.0.0+incompatible.zip",
			},
		},
		{
			// .info may name a branch or revision, not just a version.
			path: "example.com/m/@v/master.info",
			want: Request{
				Module:   "example.com/m",
				Version:  "master",
				Endpoint: EndpointInfo,
				Key:      "example.com/m/@v/master.info",
			},
		},
		{
			// A module whose last element is "latest" is still a module.
			path: "example.com/latest/@v/list",
			want: Request{
				Module:   "example.com/latest",
				Endpoint: EndpointList,
				Key:      "example.com/latest/@v/list",
			},
		},
		{
			// Inconsistent major version suffix on an immutable endpoint.
			path:    "example.com/m/v2/@v/v1.0.0.zip",
			wantErr: true,
		},
		{
			// Not a canonical version on an immutable endpoint.
			path:    "example.com/m/@v/v1.0.zip",
			wantErr: true,
		},
		{
			// .info rejects an empty version token.
			path:    "example.com/m/@v/.info",
			wantErr: true,
		},
		{
			// .mod rejects an empty version token.
			path:    "example.com/m/@v/.mod",
			wantErr: true,
		},
		{
			// No module named.
			path:    "/@v/list",
			wantErr: true,
		},
		{
			// Unrecognized endpoint suffix.
			path:    "example.com/m/@v/nope",
			wantErr: true,
		},
		{
			// Not a protocol path at all.
			path:    "hello",
			wantErr: true,
		},
		{
			// The @v separator can't appear inside a module path.
			path:    "example.com/m/@v/list/extra",
			wantErr: true,
		},
		{
			// Malformed case-encoding.
			path:    "example.com/!/@v/list",
			wantErr: true,
		},
		{
			// Module paths can't contain @.
			path:    "example.com/@v/m/@v/list",
			wantErr: true,
		},
		{
			// The first module path element must contain a dot.
			path:    "nomod/@v/list",
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.path, func(t *testing.T) {
			got, err := Parse(test.path)
			if test.wantErr {
				if err == nil {
					t.Fatalf("Parse(%q) = %+v, want error", test.path, got)
				}

				return
			}

			if err != nil {
				t.Fatalf("Parse(%q) failed: %v", test.path, err)
			}

			if got != test.want {
				t.Errorf("Parse(%q) = %+v, want %+v", test.path, got, test.want)
			}
		})
	}
}

func TestParse_ImmutableClassification(t *testing.T) {
	for endpoint, want := range map[Endpoint]bool{
		EndpointList:   false,
		EndpointInfo:   false,
		EndpointMod:    true,
		EndpointZip:    true,
		EndpointLatest: false,
	} {
		if got := endpoint.Immutable(); got != want {
			t.Errorf("%v.Immutable() = %v, want %v", endpoint, got, want)
		}
	}
}

func TestParse_KeyRoundTrip(t *testing.T) {
	// The cache key must be re-parseable to the same request: the URL
	// space is canonical, so a request and its key describe one object.
	req, err := Parse("rsc.io/!andrew/quic/@v/v1.0.0.zip")
	if err != nil {
		t.Fatal(err)
	}

	again, err := Parse("/" + req.Key)
	if err != nil {
		t.Fatal(err)
	}

	if again != req {
		t.Errorf("re-parsing the key gave %+v, want %+v", again, req)
	}
}

// TestImmutableKey: a key says what its request's endpoint did, an .info
// for a version that looks like a file name included.
func TestImmutableKey(t *testing.T) {
	for _, path := range []string{
		"golang.org/x/text/@v/list",
		"golang.org/x/text/@v/v0.3.0.info",
		"golang.org/x/text/@v/v0.3.0.mod",
		"golang.org/x/text/@v/v0.3.0.zip",
		"golang.org/x/text/@v/master.zip.info",
		"golang.org/x/text/@latest",
		"rsc.io/!andrew/quic/@v/v1.0.0.zip",
	} {
		req, err := Parse(path)
		if err != nil {
			t.Fatalf("Parse(%q): %v", path, err)
		}

		if got, want := ImmutableKey(req.Key), req.Endpoint.Immutable(); got != want {
			t.Errorf("ImmutableKey(%q) = %v, want %v", req.Key, got, want)
		}
	}
}
