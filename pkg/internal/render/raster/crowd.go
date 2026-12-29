package raster

import "math"

// maxSortedEdges is the most edges a pixel row may hold and still be cut at its
// vertices and have its crossings sorted. A row of more is crowded: it has its
// uniform bands alone, and a [crowdedRow] counts its crossings. A row of
// thousands of edges has more vertices than [maxRowVertexCuts] lets it cut at,
// so its cuts would follow a few of them only, and each costs a pass over every
// edge. The error stays within the bound [subBands] gives.
//
// # Corpus evidence
//
//   - All corpora: one PDF in five, rendered, flattened and redacted, holds at
//     most 1,840 edges in a pixel row.
const maxSortedEdges = 1 << 12

// crowdedCells is how many cells a pixel of a [crowdedRow] is cut into, side by
// side: a crossing moves by 1/128 of a pixel at most, half of what one band
// needs to change an 8-bit coverage.
const crowdedCells = 64

// crowdedRow gathers the edges of one pixel row in memory that follows the
// width of the row, and coverage in time linear in both: it counts, for each
// band, how the winding number changes from one cell to the next.
type crowdedRow struct {
	width int
	// turns holds the change at the left side of each cell, band after band, and
	// used marks the pixels that hold one.
	turns []int32
	used  []bool
}

// crowdedBytes is how many bytes a [crowdedRow] holds for each pixel.
const crowdedBytes = subBands * (4*crowdedCells + 1)

func newCrowdedRow(width int) *crowdedRow {
	// fits int: a caller holds the raster, of a row or more, under its pixel budget
	return &crowdedRow{width: width, turns: make([]int32, subBands*crowdedCells*width), used: make([]bool, subBands*width)}
}

// countRow is [scanRow] for a crowded row. It returns the memory for the next one,
// row unless that is nil.
func countRow(row *crowdedRow, acc []float64, active []edge, rule FillRule, bx0 int, top float64) *crowdedRow {
	if row == nil {
		row = newCrowdedRow(len(acc))
	}
	for i := range active {
		row.add(&active[i], bx0, top)
	}
	row.read(rule, acc)
	return row
}

// add counts the crossings of e with the middles of the bands of the row of
// pixels at top, whose first pixel is bx0.
func (c *crowdedRow) add(e *edge, bx0 int, top float64) {
	slope := (e.x1 - e.x0) / (e.y1 - e.y0)
	cells := c.width * crowdedCells // fits int: the length of a band of turns
	for b := range subBands {
		y := top + float64((float64(b)+0.5)/subBands)
		if y < e.y0 || y >= e.y1 {
			continue
		}
		x := min(max(e.x0+float64((y-e.y0)*slope), min(e.x0, e.x1)), max(e.x0, e.x1))
		cell := max(int(math.Floor(float64((x-float64(bx0))*crowdedCells)+0.5)), 0)
		if cell >= cells {
			continue
		}
		c.used[b*c.width+cell/crowdedCells] = true
		if e.dir > 0 {
			c.turns[b*cells+cell]++
		} else {
			c.turns[b*cells+cell]--
		}
	}
}

// read adds to acc the coverage of the edges added, under rule, and clears the
// row.
func (c *crowdedRow) read(rule FillRule, acc []float64) {
	for b := range subBands {
		winding := 0
		for x := range c.width {
			at := b*c.width + x
			if !c.used[at] {
				if inside(rule, winding) {
					acc[x] += 1.0 / subBands
				}
				continue
			}
			c.used[at] = false
			cells := c.turns[at*crowdedCells:][:crowdedCells]
			in := 0
			for i, turn := range cells {
				if winding += int(turn); inside(rule, winding) {
					in++
				}
				cells[i] = 0
			}
			acc[x] += float64(float64(in) / (subBands * crowdedCells))
		}
	}
}
