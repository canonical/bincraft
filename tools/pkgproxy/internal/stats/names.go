// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package stats

import "strings"

// SnapName is the snap a blob belongs to, as far as AssociateSnap knows.
type SnapName struct {
	Name     string
	Revision int
}

// SnapNames returns the snap of every blob hash AssociateSnap named, for
// telling which snap fills the cache: the cache knows blobs by hash only
// (docs/design/stats.md §13.3).
func (r *Recorder) SnapNames() map[string]SnapName {
	if r == nil {
		return nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	names := make(map[string]SnapName, len(r.snap))

	for hexHash, e := range r.snap {
		if e.Name != "" {
			names[hexHash] = SnapName{Name: e.Name, Revision: e.Revision}
		}
	}

	return names
}

// DockerRepos returns, for the hex digest of every container registry
// blob served, the repository it was served through most often (the
// alphabetically first on a tie). The cache keeps a blob once per digest
// (docs/design/docker.md §19.4), so this is the only record of which image a
// layer belongs to.
func (r *Recorder) DockerRepos() map[string]string {
	if r == nil {
		return nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	repos := make(map[string]string, len(r.docker))
	served := make(map[string]int64, len(r.docker))

	for key, e := range r.docker {
		repo, digest, ok := strings.Cut(key, "@")
		if !ok {
			continue
		}

		_, hexDigest, ok := strings.Cut(digest, ":")
		if !ok {
			continue
		}

		n := e.Hits + e.Fetches
		if old, seen := repos[hexDigest]; !seen || n > served[hexDigest] || (n == served[hexDigest] && repo < old) {
			repos[hexDigest], served[hexDigest] = repo, n
		}
	}

	return repos
}

// BytesSaved returns the downloads the cache saved, of all time, by kind
// (TypeApt, TypeSnap, ...): the sum of the bytes the hits sent over every
// entry of the kind that is content (see IsContent). Kinds with nothing
// saved are absent.
func (r *Recorder) BytesSaved() map[string]int64 {
	if r == nil {
		return nil
	}

	saved, _ := r.served()

	return saved
}

// MetadataServed returns the bytes of metadata (see IsContent) the hits
// sent from the cache, of all time, over every kind: served, but not a
// download saved.
func (r *Recorder) MetadataServed() int64 {
	_, metadata := r.served()

	return metadata
}

// served sums the bytes the hits sent from the cache: of content by kind,
// leaving out kinds with none, and of metadata.
func (r *Recorder) served() (content map[string]int64, metadata int64) {
	if r == nil {
		return nil, 0
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	content = make(map[string]int64, 5)
	add := func(typ, key string, c counters) {
		switch {
		case c.Saved <= 0:
		case IsContent(typ, key):
			content[typ] += c.Saved
		default:
			metadata += c.Saved
		}
	}

	for typ, m := range map[string]map[string]entry{TypeApt: r.apt, TypeGoMod: r.goMod, TypeLxd: r.lxd, TypeDocker: r.docker} {
		for key, e := range m {
			add(typ, key, e.counters)
		}
	}

	for key, e := range r.snap {
		add(TypeSnap, key, e.counters)
	}

	return content, metadata
}
