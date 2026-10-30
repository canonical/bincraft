// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"runtime/debug"
)

// Version strings buildVersion returns when the build says too little.
const (
	// develVersion is what the go command records as the main module's
	// version when it knows nothing better.
	develVersion = "(devel)"
	// unknownVersion is what buildVersion says without any build
	// information, as in a test binary.
	unknownVersion = "unknown"
)

// shortRevisionLen is how much of a VCS revision a development build's
// version shows, as much as a Go pseudo-version does.
const shortRevisionLen = 12

// pkgproxyVersion returns the version of this build of pkgproxy (and so of
// pkgproxyctl, the same binary): see buildVersion.
func pkgproxyVersion() string {
	info, _ := debug.ReadBuildInfo()

	return buildVersion(info)
}

// buildVersion returns the version info records for the main module.
//
// The go command records it on its own: the module version for "go
// install ...@v0.9.0", and, for a build from a git checkout such as the
// snap's, the tag of the commit (v0.9.0) or a pseudo-version naming the
// commit after the last tag (v0.9.1-0.20261023095609-14117b5dc63a), with
// "+dirty" for uncommitted changes. A build that has only "(devel)" says
// which commit it was built from instead, when it knows.
func buildVersion(info *debug.BuildInfo) string {
	if info == nil {
		return unknownVersion
	}

	if v := info.Main.Version; v != "" && v != develVersion {
		return v
	}

	var revision, modified string

	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value
		}
	}

	if revision == "" {
		if info.Main.Version == develVersion {
			return develVersion
		}

		return unknownVersion
	}

	if len(revision) > shortRevisionLen {
		revision = revision[:shortRevisionLen]
	}

	if modified == "true" {
		revision += "+dirty"
	}

	return develVersion + " " + revision
}
