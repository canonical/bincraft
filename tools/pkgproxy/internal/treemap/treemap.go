// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package treemap lays out a treemap: rectangles whose areas are
// proportional to the sizes they stand for, filling a parent rectangle.
// See docs/design/setup-page.md §20.7.
package treemap

import (
	"math"
	"sort"
)

// Rect is an axis-aligned rectangle: its top-left corner and its extent.
type Rect struct {
	X, Y, W, H float64
}

// Inset returns r shrunk by d on every side, or an empty rectangle at r's
// centre when r is not wide or tall enough for that.
func (r Rect) Inset(d float64) Rect {
	if r.W <= 2*d || r.H <= 2*d {
		return Rect{X: r.X + r.W/2, Y: r.Y + r.H/2}
	}

	return Rect{X: r.X + d, Y: r.Y + d, W: r.W - 2*d, H: r.H - 2*d}
}

// Squarify divides r into one rectangle per size, in the order of sizes,
// each with an area proportional to its size, using the squarified
// treemap algorithm of Bruls, Huizing and van Wijk (2000): items are
// placed largest first, in rows along the shorter side of what is left,
// and a row grows for as long as that does not worsen its most elongated
// rectangle. Sizes that are not positive get an empty rectangle.
func Squarify(r Rect, sizes []float64) []Rect {
	out := make([]Rect, len(sizes))

	var total float64

	order := make([]int, 0, len(sizes))

	for i, s := range sizes {
		if s > 0 && !math.IsInf(s, 0) {
			order = append(order, i)
			total += s
		}
	}

	if total == 0 || r.W <= 0 || r.H <= 0 {
		return out
	}

	sort.SliceStable(order, func(a, b int) bool { return sizes[order[a]] > sizes[order[b]] })

	scale := r.W * r.H / total
	areas := make([]float64, len(order))

	for k, i := range order {
		areas[k] = sizes[i] * scale
	}

	free := r
	start := 0

	for start < len(areas) {
		side := min(free.W, free.H)
		end := start + 1
		sum := areas[start]

		for end < len(areas) && worst(areas[start:end+1], sum+areas[end], side) <= worst(areas[start:end], sum, side) {
			sum += areas[end]
			end++
		}

		// The last row takes all that is left, so rounding cannot leave
		// a sliver of the parent uncovered.
		if end == len(areas) {
			sum = free.W * free.H
			rowScale := sum / sumOf(areas[start:end])

			for k := start; k < end; k++ {
				areas[k] *= rowScale
			}
		}

		free = placeRow(free, areas[start:end], sum, order[start:end], out)
		start = end
	}

	return out
}

// worst returns the largest aspect ratio (long side over short side) of
// the rectangles a row of areas, summing to sum, gets along a side of
// length side.
func worst(row []float64, sum, side float64) float64 {
	if sum == 0 {
		return math.Inf(1)
	}

	hi, lo := row[0], row[0]
	for _, a := range row[1:] {
		hi, lo = max(hi, a), min(lo, a)
	}

	s2, w2 := sum*sum, side*side

	return max(w2*hi/s2, s2/(w2*lo))
}

func sumOf(xs []float64) float64 {
	var s float64
	for _, x := range xs {
		s += x
	}

	return s
}

// placeRow lays the row of areas, summing to sum, along the shorter side
// of free, writing rectangle k to out[index[k]], and returns what is left
// of free.
func placeRow(free Rect, areas []float64, sum float64, index []int, out []Rect) Rect {
	if free.W >= free.H {
		// A column at the left edge, as tall as free.
		width := sum / free.H
		y := free.Y

		for k, a := range areas {
			h := a / width
			out[index[k]] = Rect{X: free.X, Y: y, W: width, H: h}
			y += h
		}

		return Rect{X: free.X + width, Y: free.Y, W: max(free.W-width, 0), H: free.H}
	}

	// A row at the top edge, as wide as free.
	height := sum / free.W
	x := free.X

	for k, a := range areas {
		w := a / height
		out[index[k]] = Rect{X: x, Y: free.Y, W: w, H: height}
		x += w
	}

	return Rect{X: free.X, Y: free.Y + height, W: free.W, H: max(free.H-height, 0)}
}
