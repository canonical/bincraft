// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package cacheusage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/stats"
)

// writeFile writes size bytes at dir/rel, returning what it takes on disk.
func writeFile(t *testing.T, dir, rel string, size int) int64 {
	t.Helper()

	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}

	return diskUsage(info)
}

func TestScan(t *testing.T) {
	dir := t.TempDir()

	hello := writeFile(t, dir, "apt/objects/deb.debian.org/debian/pool/main/h/hello/hello_1_amd64.deb", 50000) +
		writeFile(t, dir, "apt/objects/deb.debian.org/debian/pool/main/h/hello/hello_1_amd64.deb.meta.json", 100)
	indexes := writeFile(t, dir, "apt/objects/deb.debian.org/debian/dists/sid/InRelease", 30000)
	snap := writeFile(t, dir, "snap/objects/sha3-384/abcdef", 70000)
	other := writeFile(t, dir, "stats.json", 10) + writeFile(t, dir, "apt/tmp/obj-1", 20000)

	rep, err := Scan(context.Background(), dir, Names{Snaps: map[string]stats.SnapName{"abcdef": {Name: "hello", Revision: 3}}})
	if err != nil {
		t.Fatal(err)
	}

	if want := hello + indexes + snap + other; rep.Total != want {
		t.Errorf("Total = %d, want %d", rep.Total, want)
	}

	got := map[string]Kind{}
	for _, k := range rep.Kinds {
		got[k.Kind] = k
	}

	if len(got) != 3 {
		t.Fatalf("kinds = %+v, want apt, snap and other", rep.Kinds)
	}

	apt := got[stats.TypeApt]
	if apt.Size != hello+indexes || len(apt.Groups) != 1 || apt.Groups[0].Name != "deb.debian.org/debian" {
		t.Fatalf("apt = %+v", apt)
	}

	leaves := map[Leaf]bool{}
	for _, l := range apt.Groups[0].Leaves {
		leaves[l] = true
	}

	if !leaves[Leaf{Name: "hello", Size: hello}] || !leaves[Leaf{Label: LabelIndexes, Size: indexes}] {
		t.Errorf("apt leaves = %+v", apt.Groups[0].Leaves)
	}

	if s := got[stats.TypeSnap]; s.Groups[0].Name != "hello" || s.Groups[0].Leaves[0] != (Leaf{Name: "3", Size: snap}) {
		t.Errorf("snap = %+v", s)
	}

	if o := got[KindOther]; o.Size != other || o.Groups[0].Label != LabelOther || len(o.Groups[0].Leaves) != 0 {
		t.Errorf("other = %+v", o)
	}

	for i := 1; i < len(rep.Kinds); i++ {
		if rep.Kinds[i].Size > rep.Kinds[i-1].Size {
			t.Errorf("kinds are not largest first: %+v", rep.Kinds)
		}
	}
}

func TestScanEmptyAndMissing(t *testing.T) {
	rep, err := Scan(context.Background(), t.TempDir(), Names{})
	if err != nil || rep.Total != 0 || len(rep.Kinds) != 0 {
		t.Errorf("Scan of an empty dir = %+v, %v", rep, err)
	}

	if _, err := Scan(context.Background(), filepath.Join(t.TempDir(), "missing"), Names{}); err == nil {
		t.Error("Scan of a missing dir succeeded")
	}
}

func TestScanCancelled(t *testing.T) {
	dir := t.TempDir()
	for i := range checkEvery + 1 {
		writeFile(t, dir, fmt.Sprintf("go/objects/m/@v/v0.0.%d.mod", i), 1)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := Scan(ctx, dir, Names{}); err == nil {
		t.Error("a cancelled Scan succeeded")
	}
}

// zipf returns n sizes summing to about total, the i-th of them
// proportional to 1/i: a few large items and a long tail of small ones, as
// in a real cache.
func zipf(n int, total int64) []int64 {
	var h float64
	for i := 1; i <= n; i++ {
		h += 1 / float64(i)
	}

	sizes := make([]int64, n)
	for i := range sizes {
		sizes[i] = max(1, int64(float64(total)/(float64(i+1)*h)))
	}

	return sizes
}

// equal returns n sizes of size each.
func equal(n int, size int64) []int64 {
	sizes := make([]int64, n)
	for i := range sizes {
		sizes[i] = size
	}

	return sizes
}

// testKind accumulates one kind of groups, each of the given leaf sizes.
func testKind(groups ...[]int64) *kindAcc {
	ka := &kindAcc{groups: map[name]*groupAcc{}}

	for g, leaves := range groups {
		ga := &groupAcc{leaves: map[name]int64{}}

		for l, size := range leaves {
			ga.leaves[name{Name: fmt.Sprintf("l%04d", l)}] = size
			ga.size += size
		}

		ka.groups[name{Name: fmt.Sprintf("g%04d", g)}] = ga
		ka.size += ga.size
	}

	return ka
}

func TestReduceLimits(t *testing.T) {
	const gb, mb = 1 << 30, 1 << 20

	goModules := make([][]int64, 157)
	for i, size := range zipf(157, 104*mb) {
		goModules[i] = []int64{size}
	}

	smallGroups := [][]int64{equal(10, 96*mb)}
	for range 11 {
		smallGroups = append(smallGroups, equal(5, 2*mb))
	}

	for _, tc := range []struct {
		name  string
		kinds map[string]*kindAcc
		// kind is the kind checked; groups and more its groups kept and
		// folded; leaves and moreLeaves those of its group number group.
		kind               string
		groups, more       int
		group              int
		leaves, moreLeaves int
	}{
		{
			// Beside 7.8 GB of apt, the Go modules take 1/76 of the cache;
			// they still show their largest, at MinKindBudget/2 groups.
			name: "a small kind shows its own largest",
			kinds: map[string]*kindAcc{
				stats.TypeApt:   testKind([]int64{7800 * mb}),
				stats.TypeGoMod: testKind(goModules...),
			},
			kind: stats.TypeGoMod, groups: MinKindBudget / 2, more: 157 - MinKindBudget/2,
			leaves: 1,
		},
		{
			// 800 source packages of one archive: MapBudget-1 leaves and
			// the rest; the 1/i tail beyond that is below MinShareOf.
			name:  "a large group shows many leaves",
			kinds: map[string]*kindAcc{stats.TypeApt: testKind(zipf(800, 3*gb))},
			kind:  stats.TypeApt, groups: 1,
			leaves: MapBudget - 1, moreLeaves: 800 - (MapBudget - 1),
		},
		{
			// A group of a tenth of the kind gets a tenth of its budget:
			// 30, one of them for the rest.
			name:  "leaves follow the group's share",
			kinds: map[string]*kindAcc{stats.TypeSnap: testKind(equal(100, 9*mb), equal(100, mb))},
			kind:  stats.TypeSnap, groups: 2, group: 1,
			leaves: MapBudget/10 - 1, moreLeaves: 100 - (MapBudget/10 - 1),
		},
		{
			name:  "a large enough group keeps every leaf",
			kinds: map[string]*kindAcc{stats.TypeSnap: testKind(equal(100, 9*mb), equal(100, mb))},
			kind:  stats.TypeSnap, groups: 2, group: 0,
			leaves: 100,
		},
		{
			// 10 MB of a 1 GB kind with budget 32 is less than one
			// rectangle's worth: such a group is drawn whole.
			name: "a group too small for leaves is drawn whole",
			kinds: map[string]*kindAcc{
				stats.TypeApt:   testKind([]int64{99 * gb}),
				stats.TypeGoMod: testKind(smallGroups...),
			},
			kind: stats.TypeGoMod, groups: 12, group: 11,
			leaves: 0, moreLeaves: 5,
		},
		{
			name:  "slivers are folded",
			kinds: map[string]*kindAcc{stats.TypeLxd: testKind([]int64{gb, 1, 1})},
			kind:  stats.TypeLxd, groups: 1,
			leaves: 1, moreLeaves: 2,
		},
		{
			name:  "at most MaxGroups groups",
			kinds: map[string]*kindAcc{stats.TypeDocker: testKind(equalGroups(100, []int64{mb})...)},
			kind:  stats.TypeDocker, groups: MaxGroups, more: 100 - MaxGroups,
			leaves: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := reduce(tc.kinds)

			var total int64

			for _, k := range rep.Kinds {
				total += k.Size
				checkSums(t, k)
			}

			if total != rep.Total {
				t.Errorf("kinds %d != total %d", total, rep.Total)
			}

			i := slices.IndexFunc(rep.Kinds, func(k Kind) bool { return k.Kind == tc.kind })
			if i < 0 {
				t.Fatalf("no kind %s in %+v", tc.kind, rep.Kinds)
			}

			k := rep.Kinds[i]
			if len(k.Groups) != tc.groups || k.More.Count != tc.more {
				t.Fatalf("%d groups and %d more, want %d and %d", len(k.Groups), k.More.Count, tc.groups, tc.more)
			}

			g := k.Groups[tc.group]
			if len(g.Leaves) != tc.leaves || g.More.Count != tc.moreLeaves {
				t.Errorf("group %s: %d leaves and %d more, want %d and %d", g.Name, len(g.Leaves), g.More.Count, tc.leaves, tc.moreLeaves)
			}
		})
	}
}

// equalGroups is n groups of the given leaf sizes.
func equalGroups(n int, leaves []int64) [][]int64 {
	groups := make([][]int64, n)
	for i := range groups {
		groups[i] = leaves
	}

	return groups
}

// checkSums checks that what k keeps and folds adds up, and that it is
// kept largest first.
func checkSums(t *testing.T, k Kind) {
	t.Helper()

	sum := k.More.Size

	for i, g := range k.Groups {
		sum += g.Size

		if i > 0 && g.Size > k.Groups[i-1].Size {
			t.Errorf("%s: group %s is larger than the one before it", k.Kind, g.Name)
		}

		leaves := g.More.Size
		for _, l := range g.Leaves {
			leaves += l.Size
		}

		if leaves != g.Size {
			t.Errorf("%s/%s: leaves and more %d != %d", k.Kind, g.Name, leaves, g.Size)
		}
	}

	if sum != k.Size {
		t.Errorf("%s: groups and more %d != %d", k.Kind, sum, k.Size)
	}
}
