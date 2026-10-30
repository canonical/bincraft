// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"encoding/json"
	"sort"
)

// Stat type discriminators for Entry.Type — one per proxy that feeds the
// unified /pkgproxy/v1/stats report.
const (
	TypeApt    = "apt"
	TypeSnap   = "snap"
	TypeGoMod  = "gomod"
	TypeLxd    = "lxd"
	TypeDocker = "docker"
)

// Entry is one cache item's reportable stats, tagged with which proxy it
// came from — the single unified shape behind /pkgproxy/v1/stats and
// `pkgproxyctl stats`'s table (see docs/design/stats.md).
//
// For TypeApt, TypeGoMod, TypeLxd, and TypeDocker, Key identifies one
// cached object and SizeBytes is that object's size: for apt, a pool/**
// file or a dists/** index, with its archive; for Go modules, a module
// proxy object (.zip, .mod, .info, list or @latest); for LXD, an image
// file or a simplestreams index or catalog, as "<remote>/<path>"; for
// Docker, an image blob, as "<repository>@<digest>". For TypeSnap, Key is
// a snap name
// and the entry is a rollup across every cached revision of that snap
// (see appendSnapEntries's doc comment on the "" bucket): SizeBytes is
// the most-recently-active revision's size — a representative sample,
// not a sum, since a name spans many differently-sized revisions — and
// Fetches holds the rolled-up download count (hits + origin fetches
// across all revisions) rather than a per-object fetch count.
//
// BytesSaved is what the hits sent from the cache: the whole object for a
// GET, the range for a Range request, nothing for a HEAD or a 304.
// Content says whether that is a download saved, the object being content
// rather than metadata (see IsContent); a snap rollup always is.
type Entry struct {
	Type       string `json:"type"`
	Key        string `json:"key"`
	Content    bool   `json:"content"`
	SizeBytes  int64  `json:"size-bytes"`
	Hits       int64  `json:"hits"`
	Fetches    int64  `json:"fetches"`
	BytesSaved int64  `json:"bytes-saved"`
}

// UnmarshalJSON decodes e as the stats API sends it. An entry without
// "content", from a pkgproxy before 0.9.0, is classified by IsContent, as
// a newer one would have classified it.
func (e *Entry) UnmarshalJSON(data []byte) error {
	type plain Entry

	var wire struct {
		plain

		Content *bool `json:"content"`
	}

	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}

	*e = Entry(wire.plain)

	if wire.Content != nil {
		e.Content = *wire.Content
	} else {
		e.Content = IsContent(e.Type, e.Key)
	}

	return nil
}

// sortAndLimitByBytesSaved sorts entries by BytesSaved descending,
// tiebreaking on Type then Key ascending for stability, then truncates to
// limit (limit <= 0 means unbounded) — shared by the all-time and
// windowed (Since) report.
func sortAndLimitByBytesSaved(entries []Entry, limit int) []Entry {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].BytesSaved != entries[j].BytesSaved {
			return entries[i].BytesSaved > entries[j].BytesSaved
		}

		if entries[i].Type != entries[j].Type {
			return entries[i].Type < entries[j].Type
		}

		return entries[i].Key < entries[j].Key
	})

	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}

	return entries
}

// TopByBytesSaved returns up to limit cache entries across every proxy
// (apt, snap, go modules, LXD images, Docker images) that have been served
// from the cache at least once, ordered by BytesSaved (the bytes its hits sent) descending — the "heaviest" items,
// i.e. those saving the most bandwidth by being cached. limit <= 0 means
// unbounded.
func (r *Recorder) TopByBytesSaved(limit int) []Entry {
	if r == nil {
		return nil
	}

	r.mu.Lock()

	entries := make([]Entry, 0, len(r.apt)+len(r.goMod)+len(r.lxd)+len(r.docker)+len(r.snap))
	entries = appendEntries(entries, TypeApt, r.apt)
	entries = appendEntries(entries, TypeGoMod, r.goMod)
	entries = appendEntries(entries, TypeLxd, r.lxd)
	entries = appendEntries(entries, TypeDocker, r.docker)
	entries = appendSnapEntries(entries, r.snap)

	r.mu.Unlock()

	return sortAndLimitByBytesSaved(entries, limit)
}

// appendEntries appends one Entry of type typ for each key in m that has
// been served from cache at least once.
func appendEntries(entries []Entry, typ string, m map[string]entry) []Entry {
	for key, e := range m {
		if e.Hits == 0 {
			continue
		}

		entries = append(entries, Entry{
			Type:       typ,
			Key:        key,
			Content:    IsContent(typ, key),
			SizeBytes:  e.Size,
			Hits:       e.Hits,
			Fetches:    e.Fetches,
			BytesSaved: e.Saved,
		})
	}

	return entries
}

// appendSnapEntries rolls m (per-blob counters) up by owning snap name —
// see Recorder.AssociateSnap — and appends one Entry per name that has
// been served from cache at least once. Blobs never associated with a
// name are grouped under the empty Key "" rather than dropped, so totals
// still add up across the whole snap cache. SizeBytes is taken from
// whichever underlying revision was most recently active (see
// ladder.lastTouch) — not summed or averaged across revisions, since
// those can be genuinely different sizes; a representative single value
// reads far better than the "0 B" a rollup with no clear single size
// used to show (gitlab.com/zygoon/pkgproxy#21).
func appendSnapEntries(entries []Entry, m map[string]snapEntry) []Entry {
	byName := make(map[string]*Entry, len(m))
	lastTouch := make(map[string]int64, len(m))

	for _, e := range m {
		se, ok := byName[e.Name]
		if !ok {
			se = &Entry{Type: TypeSnap, Key: e.Name, Content: true}
			byName[e.Name] = se
		}

		se.Fetches += e.Hits + e.Fetches
		se.Hits += e.Hits
		se.BytesSaved += e.Saved

		if touch := e.Trace.lastTouch(); touch > lastTouch[e.Name] {
			lastTouch[e.Name] = touch
			se.SizeBytes = e.Size
		}
	}

	for _, se := range byName {
		if se.Hits == 0 {
			continue
		}

		entries = append(entries, *se)
	}

	return entries
}
