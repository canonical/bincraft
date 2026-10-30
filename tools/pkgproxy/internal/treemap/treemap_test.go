// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package treemap_test

import (
	"math"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/treemap"
)

const eps = 1e-9

func near(a, b float64) bool { return math.Abs(a-b) < eps }

func nearRect(a, b treemap.Rect) bool {
	return near(a.X, b.X) && near(a.Y, b.Y) && near(a.W, b.W) && near(a.H, b.H)
}

// TestSquarifyPaperExample pins the worked example of Bruls, Huizing and
// van Wijk: sizes 6, 6, 4, 3, 2, 2, 1 in a 6 by 4 rectangle end up in
// the rows [6 6], [4 3], [2], [2] and [1].
func TestSquarifyPaperExample(t *testing.T) {
	got := treemap.Squarify(treemap.Rect{W: 6, H: 4}, []float64{6, 6, 4, 3, 2, 2, 1})
	want := []treemap.Rect{
		{X: 0, Y: 0, W: 3, H: 2},
		{X: 0, Y: 2, W: 3, H: 2},
		{X: 3, Y: 0, W: 12.0 / 7, H: 7.0 / 3},
		{X: 3 + 12.0/7, Y: 0, W: 9.0 / 7, H: 7.0 / 3},
		{X: 3, Y: 7.0 / 3, W: 1.2, H: 5.0 / 3},
		{X: 4.2, Y: 7.0 / 3, W: 1.2, H: 5.0 / 3},
		{X: 5.4, Y: 7.0 / 3, W: 0.6, H: 5.0 / 3},
	}

	for i := range want {
		if !nearRect(got[i], want[i]) {
			t.Errorf("rect %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestSquarifyInvariants(t *testing.T) {
	for _, tc := range []struct {
		name  string
		r     treemap.Rect
		sizes []float64
	}{
		{"one", treemap.Rect{X: 10, Y: 20, W: 100, H: 50}, []float64{42}},
		{"equal", treemap.Rect{W: 100, H: 100}, []float64{1, 1, 1, 1, 1, 1, 1, 1, 1}},
		{"unsorted", treemap.Rect{W: 1000, H: 500}, []float64{1, 500, 3, 70, 70, 2000, 9}},
		{"skewed", treemap.Rect{W: 300, H: 200}, []float64{1e9, 1, 1, 1}},
		{"tall", treemap.Rect{W: 1, H: 1000}, []float64{5, 4, 3, 2, 1}},
		{"zeros", treemap.Rect{W: 10, H: 10}, []float64{0, 3, -1, 1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := treemap.Squarify(tc.r, tc.sizes)
			if len(got) != len(tc.sizes) {
				t.Fatalf("got %d rects for %d sizes", len(got), len(tc.sizes))
			}

			var total float64

			for _, s := range tc.sizes {
				if s > 0 {
					total += s
				}
			}

			area := tc.r.W * tc.r.H

			var covered float64

			for i, s := range tc.sizes {
				g := got[i]
				if s <= 0 {
					if g != (treemap.Rect{}) {
						t.Errorf("size %v got %+v, want an empty rect", s, g)
					}

					continue
				}

				if math.Abs(g.W*g.H-s/total*area) > 1e-6*area {
					t.Errorf("size %v got area %v, want %v", s, g.W*g.H, s/total*area)
				}

				if g.X < tc.r.X-eps || g.Y < tc.r.Y-eps || g.X+g.W > tc.r.X+tc.r.W+1e-6 || g.Y+g.H > tc.r.Y+tc.r.H+1e-6 {
					t.Errorf("rect %+v is outside %+v", g, tc.r)
				}

				covered += g.W * g.H

				for j := range i {
					if tc.sizes[j] > 0 && overlap(g, got[j]) > 1e-6*area {
						t.Errorf("rects %d and %d overlap: %+v, %+v", i, j, g, got[j])
					}
				}
			}

			if math.Abs(covered-area) > 1e-6*area {
				t.Errorf("rects cover %v of %v", covered, area)
			}
		})
	}
}

func TestSquarifyEmpty(t *testing.T) {
	if got := treemap.Squarify(treemap.Rect{W: 10, H: 10}, nil); len(got) != 0 {
		t.Errorf("got %v for no sizes", got)
	}

	if got := treemap.Squarify(treemap.Rect{W: 0, H: 10}, []float64{1}); got[0] != (treemap.Rect{}) {
		t.Errorf("got %v in an empty parent", got)
	}

	if got := treemap.Squarify(treemap.Rect{W: 10, H: 10}, []float64{0, 0}); got[0] != (treemap.Rect{}) || got[1] != (treemap.Rect{}) {
		t.Errorf("got %v for zero sizes", got)
	}
}

func TestInset(t *testing.T) {
	if got, want := (treemap.Rect{X: 1, Y: 2, W: 10, H: 6}).Inset(1), (treemap.Rect{X: 2, Y: 3, W: 8, H: 4}); got != want {
		t.Errorf("Inset = %+v, want %+v", got, want)
	}

	if got, want := (treemap.Rect{X: 0, Y: 0, W: 2, H: 6}).Inset(1), (treemap.Rect{X: 1, Y: 3}); got != want {
		t.Errorf("Inset of a narrow rect = %+v, want %+v", got, want)
	}
}

func overlap(a, b treemap.Rect) float64 {
	w := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	h := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)

	if w <= 0 || h <= 0 {
		return 0
	}

	return w * h
}
