// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package cacheusage

import (
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/module"

	"gitlab.com/zygoon/pkgproxy/internal/stats"
)

// KindOther is the kind of everything under the cache directory that is
// not a cached object: the stats and LXD index snapshots, the LXD TLS
// certificate, the Go checksum database cache, and fills in progress.
const KindOther = "other"

// The subdirectories of -cache-dir that hold each side's store.
const (
	AptDir    = "apt"
	SnapDir   = "snap"
	GoDir     = "go"
	LxdDir    = "lxd"
	DockerDir = "docker"
)

// kindDirs maps each store's subdirectory of -cache-dir to its kind, named
// as the stats API names it (stats.TypeApt, ...).
var kindDirs = map[string]string{
	AptDir:    stats.TypeApt,
	SnapDir:   stats.TypeSnap,
	GoDir:     stats.TypeGoMod,
	LxdDir:    stats.TypeLxd,
	DockerDir: stats.TypeDocker,
}

// objectsDir is the subdirectory of a store's directory that holds its
// objects (see internal/store/fslocal), and metaSuffix the suffix of an
// object's metadata sidecar there.
const (
	objectsDir = "objects"
	metaSuffix = ".meta.json"
)

// Label names a group or leaf that has no name of its own, for the page
// to translate.
type Label int

// Labels of groups and leaves.
const (
	NoLabel Label = iota
	// LabelIndexes is an apt archive's dists/** files.
	LabelIndexes
	// LabelUnknownSnap is the snaps whose blobs were never seen with a
	// name.
	LabelUnknownSnap
	// LabelSnapMetadata is everything the snap side caches but blobs:
	// info, assertions, refresh answers, searches.
	LabelSnapMetadata
	// LabelUnknownRepo is the registry blobs never served through a
	// known repository.
	LabelUnknownRepo
	// LabelRegistryMetadata is registry manifests and tags.
	LabelRegistryMetadata
	// LabelOther is everything of KindOther.
	LabelOther
)

// Names are what the stats recorder knows of objects the cache knows by
// hash only.
type Names struct {
	// Snaps maps a snap blob's sha3-384 hex hash to its snap.
	Snaps map[string]stats.SnapName
	// DockerRepos maps a registry blob's sha256 hex digest to a
	// repository it was served through.
	DockerRepos map[string]string
}

// name is a group's or a leaf's name, or the label standing in for one.
type name struct {
	Name  string
	Label Label
}

// shortHash is how many hex digits of a hash a leaf shows.
const shortHash = 12

func short(hexHash string) string {
	if len(hexHash) > shortHash {
		return hexHash[:shortHash]
	}

	return hexHash
}

// classify returns the group and leaf a cached object of kind belongs to,
// given its store key.
func classify(kind, key string, names Names) (group, leaf name) {
	switch kind {
	case stats.TypeApt:
		return classifyApt(key)
	case stats.TypeSnap:
		return classifySnap(key, names)
	case stats.TypeGoMod:
		return classifyGo(key)
	case stats.TypeLxd:
		return classifyLxd(key)
	case stats.TypeDocker:
		return classifyDocker(key, names)
	}

	return name{Label: LabelOther}, name{}
}

// classifyApt groups by archive ("<host>/<path prefix>"), and pool files
// by source package: pool/<component>/<prefix>/<source>/<file>.
func classifyApt(key string) (group, leaf name) {
	parts := strings.Split(key, "/")

	for i := 1; i < len(parts); i++ {
		archive := name{Name: strings.Join(parts[:i], "/")}

		switch parts[i] {
		case "dists":
			return archive, name{Label: LabelIndexes}
		case "pool":
			if i+4 < len(parts) {
				return archive, name{Name: parts[i+3]}
			}

			return archive, name{Name: parts[len(parts)-1]}
		}
	}

	return name{Name: parts[0]}, name{Name: parts[len(parts)-1]}
}

// classifySnap groups blobs (sha3-384/<hex>) by snap, with one leaf per
// revision, and everything else into the store metadata.
func classifySnap(key string, names Names) (group, leaf name) {
	hexHash, isBlob := strings.CutPrefix(key, "sha3-384/")
	if !isBlob || strings.Contains(hexHash, "/") {
		first, _, _ := strings.Cut(key, "/")

		return name{Label: LabelSnapMetadata}, name{Name: first}
	}

	sn, ok := names.Snaps[hexHash]
	if !ok {
		return name{Label: LabelUnknownSnap}, name{Name: short(hexHash)}
	}

	if sn.Revision > 0 {
		return name{Name: sn.Name}, name{Name: strconv.Itoa(sn.Revision)}
	}

	return name{Name: sn.Name}, name{Name: short(hexHash)}
}

// classifyGo groups by module path, with one leaf per version (its .info,
// .mod and .zip together). Keys are the module proxy protocol's URL
// space: <escaped module path>/@v/<escaped version>.<ext>, and
// <escaped module path>/@v/list or /@latest.
func classifyGo(key string) (group, leaf name) {
	mod, rest, ok := strings.Cut(key, "/@v/")
	if !ok {
		mod, rest, ok = strings.Cut(key, "/@")
		if !ok {
			return name{Name: key}, name{Name: key}
		}

		rest = "@" + rest
	}

	if p, err := module.UnescapePath(mod); err == nil {
		mod = p
	}

	for _, ext := range []string{".info", ".mod", ".zip"} {
		if v, cut := strings.CutSuffix(rest, ext); cut {
			if u, err := module.UnescapeVersion(v); err == nil {
				v = u
			}

			return name{Name: mod}, name{Name: v}
		}
	}

	return name{Name: mod}, name{Name: rest}
}

// classifyLxd groups "<remote>/<path>" keys by remote and image, the
// directories above the image's serial, with one leaf per serial: as in
// "<remote>/images/<os>/<release>/<arch>/<variant>/<serial>/<file>".
func classifyLxd(key string) (group, leaf name) {
	parts := strings.Split(key, "/")
	if len(parts) < 4 {
		return name{Name: parts[0]}, name{Name: parts[len(parts)-1]}
	}

	return name{Name: strings.Join(parts[:len(parts)-2], "/")}, name{Name: parts[len(parts)-2]}
}

// classifyDocker groups blobs (blobs/sha256/<hex>) by the repository they
// were served through, one leaf per blob, and manifests and tags into the
// registry metadata.
func classifyDocker(key string, names Names) (group, leaf name) {
	hexDigest, isBlob := strings.CutPrefix(key, "blobs/sha256/")
	if !isBlob {
		first, _, _ := strings.Cut(key, "/")

		return name{Label: LabelRegistryMetadata}, name{Name: first}
	}

	digest := name{Name: "sha256:" + short(hexDigest)}

	if repo, ok := names.DockerRepos[hexDigest]; ok {
		return name{Name: repo}, digest
	}

	return name{Label: LabelUnknownRepo}, digest
}

// LxdShortName returns a short name for an LXD group named by
// classifyLxd: the remote and the release, as "pkgproxy-ubuntu noble" for
// "pkgproxy-ubuntu/server/releases/noble" (simplestreams of Ubuntu's
// cloud images) and "pkgproxy-images debian trixie" for
// "pkgproxy-images/images/debian/trixie/amd64/default" (the LXD image
// server), or the remote and the last directory of any other layout.
func LxdShortName(group string) string {
	parts := strings.Split(group, "/")
	if len(parts) < 2 {
		return group
	}

	remote, rest := parts[0], parts[1:]

	if i := slices.Index(rest, "releases"); i >= 0 && i+1 < len(rest) {
		return remote + " " + rest[i+1]
	}

	if rest[0] == "images" && len(rest) >= 3 {
		return remote + " " + rest[1] + " " + rest[2]
	}

	return remote + " " + rest[len(rest)-1]
}
