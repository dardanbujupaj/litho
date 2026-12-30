package raster

import (
	"iter"
	"math"
	"slices"
)

// maxSortedEdges is the most edges a pixel row may hold and be cut by [rowCuts]
// and have its crossings sorted. It bounds the time a row costs: a row of more is
// crowded, cut by [rowHeights], and a [crowdedRow] counts its crossings. The edges
// of a crowded row can have few heights between them, as a dotted hairline has
// two, and then its cuts matter as much as those of any row.
//
// # Corpus evidence
//
//   - govdocs/ppt: the dotted grid lines of the charts of 000__000982.ppt.pdf put up
//     to 4,618 edges in a pixel row at 60 dpi, whose ends lie at two heights at most.
//   - govdocs/pdf: thread_000_000146.pdf has a row of 5,526 edges at 60 dpi, whose ends
//     lie at more heights than [maxRowVertexCuts].
const maxSortedEdges = 1 << 13

// maxCrowdedWidth is the most pixels a row may hold and be crowded, not
// spec-mandated: a [crowdedRow] takes a kilobyte a pixel for the uniform bands, and
// so 64 MB at most. A raster has few rows as wide as that, and their crossings are
// sorted.
const maxCrowdedWidth = 1 << 16

// isCrowded reports whether a row of width pixels that so many edges cross is
// counted by a [crowdedRow].
func isCrowded(edges, width int) bool {
	return edges > maxSortedEdges && width <= maxCrowdedWidth
}

// crowdedCells is how many cells a pixel of a [crowdedRow] is cut into, side by
// side: a crossing moves by 1/128 of a pixel at most, half of what one band
// needs to change an 8-bit coverage.
const crowdedCells = 64

// rowHeights gathers the heights a crowded row is cut at, those of the edge
// ends strictly inside it: all of them up to [maxRowVertexCuts], and past that
// the ones many ends share, by the counts of Misra and Gries.
type rowHeights struct {
	// ends is how many edge ends lie inside the row, and lost whether a height was
	// given up for want of room.
	ends int
	lost bool
	// ys holds the n heights kept, and counts how often each was met, less one
	// each time a height was given up.
	n      int
	ys     [maxRowVertexCuts]float64
	counts [maxRowVertexCuts]int
}

// add gathers the ends of e inside the row of pixels at top.
func (r *rowHeights) add(e *edge, top float64) {
	for _, y := range [2]float64{e.y0, e.y1} {
		if y > top && y < top+1 {
			r.addEnd(y)
		}
	}
}

func (r *rowHeights) addEnd(y float64) {
	r.ends++
	if i := slices.Index(r.ys[:r.n], y); i >= 0 {
		r.counts[i]++
		return
	}
	if r.n < len(r.ys) {
		r.ys[r.n], r.counts[r.n] = y, 1
		r.n++
		return
	}
	r.lost = true
	n := 0
	for i, count := range r.counts {
		if count > 1 {
			r.ys[n], r.counts[n] = r.ys[i], count-1
			n++
		}
	}
	r.n = n
}

// cuts appends to cuts the band boundaries of the row at top: the uniform cuts
// plus the heights gathered. A row with more of them than there is room for
// keeps those that stand out, among them each height that more than one end in 32
// lies at: a count falls short by one for each [maxRowVertexCuts]+1 ends at most.
func (r *rowHeights) cuts(cuts []float64, top float64) []float64 {
	first := len(cuts)
	cuts = uniformCuts(cuts, top)
	for i, y := range r.ys[:r.n] {
		if !r.lost || r.counts[i] > r.ends/maxRowVertexCuts {
			cuts = append(cuts, y)
		}
	}
	row := cuts[first:]
	slices.Sort(row)
	return cuts[:first+len(slices.Compact(row))]
}

// crowdedRow gathers the edges of one pixel row in memory that follows the
// width of the row, and coverage in time linear in both: it counts, for each
// band, how the winding number changes from one cell to the next.
type crowdedRow struct {
	width int
	// cuts holds the boundaries of the bands, top to bottom.
	cuts []float64
	// turns holds the change at the left side of each cell, band after band, and
	// used marks the pixels that hold one.
	turns []int32
	used  []bool
}

// crowdedBytes is how many bytes a [crowdedRow] holds for each pixel of a band.
const crowdedBytes = 4*crowdedCells + 1

// newCrowdedRow returns an empty row of the given width for up to bands bands.
func newCrowdedRow(width, bands int) *crowdedRow {
	pixels := bands * width // fits int: at most maxRowCuts times maxCrowdedWidth
	// fits int: pixels is, crowdedCells times
	return &crowdedRow{width: width, turns: make([]int32, pixels*crowdedCells), used: make([]bool, pixels)}
}

// part returns the bands of c from first on, to be those between cuts.
func (c *crowdedRow) part(first int, cuts []float64) crowdedRow {
	at := first * c.width // fits int: within c.used
	return crowdedRow{width: c.width, cuts: cuts, turns: c.turns[at*crowdedCells:], used: c.used[at:]}
}

// countRow is [scanRow] for a crowded row. It counts [subBands] bands at a time,
// so row, kept for the next one, stays as small whatever the cuts, and returns
// it: a new one if row is nil.
func countRow(row *crowdedRow, acc []float64, active []edge, rule FillRule, bx0 int, top float64) *crowdedRow {
	if row == nil {
		row = newCrowdedRow(len(acc), subBands)
	}
	var heights rowHeights
	for i := range active {
		heights.add(&active[i], top)
	}
	var buf [maxRowCuts]float64
	for row.cuts = range bandParts(heights.cuts(buf[:0], top), subBands) {
		for i := range active {
			row.add(&active[i], bx0)
		}
		row.read(rule, acc)
	}
	return row
}

// bandParts yields the boundaries of n of the bands between cuts at a time, or
// of those left.
func bandParts(cuts []float64, n int) iter.Seq[[]float64] {
	return func(yield func([]float64) bool) {
		for len(cuts) > 1 {
			last := min(n, len(cuts)-1)
			if !yield(cuts[:last+1]) {
				return
			}
			cuts = cuts[last:]
		}
	}
}

// add counts the crossings of e with the middles of the bands of the row, whose
// first pixel is bx0.
func (c *crowdedRow) add(e *edge, bx0 int) {
	slope := (e.x1 - e.x0) / (e.y1 - e.y0)
	cells := c.width * crowdedCells // fits int: the length of a band of turns
	for b := range len(c.cuts) - 1 {
		y := float64(c.cuts[b]/2) + float64(c.cuts[b+1]/2)
		if y < e.y0 {
			continue
		}
		if y >= e.y1 {
			return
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
	for b := range len(c.cuts) - 1 {
		h := c.cuts[b+1] - c.cuts[b]
		winding := 0
		for x := range c.width {
			at := b*c.width + x
			if !c.used[at] {
				if inside(rule, winding) {
					acc[x] += h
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
			acc[x] += float64(h * float64(float64(in)/crowdedCells))
		}
	}
}
