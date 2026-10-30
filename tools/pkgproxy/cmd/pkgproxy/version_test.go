// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"runtime/debug"
	"testing"
)

func TestBuildVersion(t *testing.T) {
	vcs := func(version, modified string) *debug.BuildInfo {
		return &debug.BuildInfo{
			Main: debug.Module{Path: "gitlab.com/zygoon/pkgproxy", Version: version},
			Settings: []debug.BuildSetting{
				{Key: "vcs", Value: "git"},
				{Key: "vcs.revision", Value: "14117b5dc63a0ce1c11ed250250475fab7ac2798"},
				{Key: "vcs.modified", Value: modified},
			},
		}
	}

	for _, tt := range []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{"no build info", nil, "unknown"},
		{"no main module", &debug.BuildInfo{}, "unknown"},
		{"go install of a tag", &debug.BuildInfo{Main: debug.Module{Version: "v0.9.0"}}, "v0.9.0"},
		{"checkout of a tag", vcs("v0.9.0", "false"), "v0.9.0"},
		{"checkout after a tag", vcs("v0.9.1-0.20261023095609-14117b5dc63a", "false"), "v0.9.1-0.20261023095609-14117b5dc63a"},
		{"modified checkout", vcs("v0.9.1-0.20261023095609-14117b5dc63a+dirty", "true"), "v0.9.1-0.20261023095609-14117b5dc63a+dirty"},
		{"devel with a revision", vcs("(devel)", "false"), "(devel) 14117b5dc63a"},
		{"modified devel", vcs("(devel)", "true"), "(devel) 14117b5dc63a+dirty"},
		{"devel without VCS", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, "(devel)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildVersion(tt.info); got != tt.want {
				t.Errorf("buildVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}
