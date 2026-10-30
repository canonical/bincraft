// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package cacheusage measures what fills pkgproxy's cache directory: how
// much of the disk each kind of download (apt, snap, Go modules, LXD
// images, Docker images) takes, broken down into groups (an archive, a
// snap, a module, an image, a repository) and their largest members, for
// the setup page's treemap. See docs/design/setup-page.md §20.7.
package cacheusage

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Limits on how much of the breakdown a Report keeps, so that its map
// stays legible and its page small: what is beyond them is summed into a
// Rest, drawn as one "N more" rectangle.
//
// Rectangles are shared out by area. A kind gets MapBudget times its
// share of the cache, but at least MinKindBudget, so that a small kind
// still shows its largest members; it keeps at most half that many groups
// (and MaxGroups), and each group gets the kind's budget times its share
// of the kind for its leaves and their rest (none below two: it is drawn
// whole). Within those counts a group or leaf is kept, largest first,
// while it takes at least 1/MinShareOf of its parent's average rectangle:
// no slivers.
//
// A kind with budget b is then drawn as at most 1.5b + 2 rectangles (its
// own, b for the leaves and rests, one per group drawn whole, its rest),
// so with the six kinds a map has at most 1.5 × (MapBudget +
// 6×MinKindBudget) + 12 = 750, whatever the cache holds.
const (
	MapBudget     = 300
	MinKindBudget = 32
	MaxGroups     = 48
	MinShareOf    = 8
)

// Report is one measurement of the cache directory. Sizes are bytes on
// disk (allocated blocks, as du counts them), each object counted with
// its metadata sidecar.
type Report struct {
	Total int64
	// Kinds are the kinds with anything on disk, largest first.
	Kinds []Kind
}

// Kind is one kind of download's share of the cache.
type Kind struct {
	Kind   string
	Size   int64
	Groups []Group
	More   Rest
}

// Group is one archive, snap, module, image or repository.
type Group struct {
	Name   string
	Label  Label
	Size   int64
	Leaves []Leaf
	More   Rest
}

// Leaf is one member of a group: a source package, a revision, a version,
// an image serial, a blob.
type Leaf struct {
	Name  string
	Label Label
	Size  int64
}

// Rest is what a Report leaves out: how many groups or leaves, and their
// total size.
type Rest struct {
	Count int
	Size  int64
}

// groupAcc and kindAcc accumulate sizes during a scan.
type groupAcc struct {
	size   int64
	leaves map[name]int64
}

type kindAcc struct {
	size   int64
	groups map[name]*groupAcc
}

// checkEvery is how many directory entries Scan visits between checks of
// its context.
const checkEvery = 1024

// Scan walks dir, the cache directory, and measures what fills it. It
// does not follow symbolic links, nor cross into another file system.
// Entries that cannot be read are skipped; only an unreadable dir is an
// error.
func Scan(ctx context.Context, dir string, names Names) (*Report, error) {
	rootInfo, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}

	rootDev := deviceOf(rootInfo)
	tally := NewTally(names)
	visited := 0

	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		visited++
		if visited%checkEvery == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}

		if err != nil {
			if p == dir {
				return err
			}

			return nil // skip what cannot be read
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}

		if d.IsDir() {
			if p != dir && deviceOf(info) != rootDev {
				return fs.SkipDir
			}

			return nil
		}

		if !info.Mode().IsRegular() {
			return nil
		}

		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return nil
		}

		tally.Add(filepath.ToSlash(rel), diskUsage(info))

		return nil
	})
	if err != nil {
		return nil, err
	}

	return tally.Report(), nil
}

// Tally sums the sizes of the files of a cache directory into a Report.
type Tally struct {
	names Names
	kinds map[string]*kindAcc
}

// NewTally returns an empty Tally naming objects known by hash with names.
func NewTally(names Names) *Tally {
	return &Tally{names: names, kinds: make(map[string]*kindAcc)}
}

// Add counts size bytes for the file at rel, a slash-separated path
// relative to the cache directory.
func (t *Tally) Add(rel string, size int64) {
	kind, key := splitPath(rel)
	add(t.kinds, kind, key, size, t.names)
}

// Report returns what t has counted, within the limits above.
func (t *Tally) Report() *Report {
	return reduce(t.kinds)
}

// splitPath returns the kind of the file at rel, a slash-separated path
// relative to the cache directory, and when it is a cached object (or its
// sidecar), the object's store key.
func splitPath(rel string) (kind, key string) {
	top, rest, ok := strings.Cut(rel, "/")
	if !ok {
		return KindOther, ""
	}

	kind, known := kindDirs[top]
	if !known {
		return KindOther, ""
	}

	key, ok = strings.CutPrefix(rest, objectsDir+"/")
	if !ok || key == "" {
		return KindOther, ""
	}

	return kind, strings.TrimSuffix(key, metaSuffix)
}

func add(kinds map[string]*kindAcc, kind, key string, size int64, names Names) {
	ka := kinds[kind]
	if ka == nil {
		ka = &kindAcc{groups: make(map[name]*groupAcc)}
		kinds[kind] = ka
	}

	ka.size += size

	group, leaf := name{Label: LabelOther}, name{}
	if kind != KindOther {
		group, leaf = classify(kind, key, names)
	}

	ga := ka.groups[group]
	if ga == nil {
		ga = &groupAcc{leaves: make(map[name]int64)}
		ka.groups[group] = ga
	}

	ga.size += size

	if leaf != (name{}) {
		ga.leaves[leaf] += size
	}
}

// reduce turns what a scan accumulated into a Report, keeping the largest
// groups and leaves within the limits above.
func reduce(kinds map[string]*kindAcc) *Report {
	rep := &Report{}

	for _, ka := range kinds {
		rep.Total += ka.size
	}

	for kind, ka := range kinds {
		k := Kind{Kind: kind, Size: ka.size}
		budget := kindBudget(ka.size, rep.Total)
		maxGroups := min(MaxGroups, budget/2)

		for _, gn := range largest(ka.groups, func(g *groupAcc) int64 { return g.size }) {
			ga := ka.groups[gn]
			if len(k.Groups) == maxGroups || !keeps(ga.size, ka.size, budget) {
				k.More.Count++
				k.More.Size += ga.size

				continue
			}

			g := Group{Name: gn.Name, Label: gn.Label, Size: ga.size}
			leafBudget := share(budget, ga.size, ka.size)

			maxLeaves := leafBudget
			if len(ga.leaves) > leafBudget {
				maxLeaves-- // the rest takes a rectangle too
			}

			for _, ln := range largest(ga.leaves, func(n int64) int64 { return n }) {
				size := ga.leaves[ln]
				if leafBudget < 2 || len(g.Leaves) == maxLeaves || !keeps(size, ga.size, leafBudget) {
					g.More.Count++
					g.More.Size += size

					continue
				}

				g.Leaves = append(g.Leaves, Leaf{Name: ln.Name, Label: ln.Label, Size: size})
			}

			k.Groups = append(k.Groups, g)
		}

		rep.Kinds = append(rep.Kinds, k)
	}

	slices.SortFunc(rep.Kinds, func(a, b Kind) int {
		if c := cmp.Compare(b.Size, a.Size); c != 0 {
			return c
		}

		return strings.Compare(a.Kind, b.Kind)
	})

	return rep
}

// kindBudget is how many rectangles a kind of size bytes gets, of a cache
// of total bytes.
func kindBudget(size, total int64) int {
	return max(MinKindBudget, share(MapBudget, size, total))
}

// share is budget times part/whole, rounded down.
func share(budget int, part, whole int64) int {
	if whole <= 0 {
		return 0
	}

	return int(float64(budget) * float64(part) / float64(whole))
}

// keeps reports whether an item of size bytes, in a parent of parentSize
// bytes drawn as budget rectangles, is large enough to be drawn: at least
// 1/MinShareOf of the parent's average rectangle.
func keeps(size, parentSize int64, budget int) bool {
	return float64(size)*float64(MinShareOf*budget) >= float64(parentSize)
}

// largest returns m's keys, largest value first, then by name.
func largest[V any](m map[name]V, size func(V) int64) []name {
	keys := make([]name, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	slices.SortFunc(keys, func(a, b name) int {
		if c := cmp.Compare(size(m[b]), size(m[a])); c != 0 {
			return c
		}

		if c := cmp.Compare(a.Label, b.Label); c != 0 {
			return c
		}

		return strings.Compare(a.Name, b.Name)
	})

	return keys
}
