package sheet

import (
	"iter"
	"sort"
)

// region is a block of a page's cells laid out together: the repeated
// rows or columns, or the page's bands, with its box on the page in sheet
// points from the top-left corner of the page's cells.
type region struct {
	rows, cols band
	x0, y0     float64
	w, h       float64
	// rtl lays the columns out from the region's right edge
	// ([grid.mirrored]); heads is set on a region beside the row
	// headings, whichever side they print on.
	rtl, heads bool
}

// x returns the left edge of sheet column c in the region's page
// coordinates; c may lie outside the region.
func (rg *region) x(g *grid, c int) float64 {
	return rg.left(g, c, c)
}

// left returns the left edge of the columns [a, b] in the region's page
// coordinates: the edge of column a, or of column b when the columns run
// from the right.
func (rg *region) left(g *grid, a, b int) float64 {
	if rg.rtl {
		return rg.x0 + rg.w - (g.colX(b+1) - g.colX(rg.cols.first))
	}
	return rg.x0 + g.colX(a) - g.colX(rg.cols.first)
}

// edge returns the x of the boundary before column c in the order of the
// columns: the left edge of column c, or its right edge when the columns
// run from the right.
func (rg *region) edge(g *grid, c int) float64 {
	if rg.rtl {
		return rg.x0 + rg.w - (g.colX(c) - g.colX(rg.cols.first))
	}
	return rg.x0 + g.colX(c) - g.colX(rg.cols.first)
}

// y returns the top edge of sheet row r in the region's page coordinates.
func (rg *region) y(g *grid, r int) float64 {
	return rg.y0 + g.rowY(r) - g.rowY(rg.rows.first)
}

// spanW returns the width of the columns [a, b].
func (g *grid) spanW(a, b int) float64 {
	return g.colX(b+1) - g.colX(a)
}

// spanH returns the height of the rows [a, b].
func (g *grid) spanH(a, b int) float64 {
	return g.rowY(b+1) - g.rowY(a)
}

// unit is a cell, or a merge, of a region: the cell that holds its value
// and style and its box.
type unit struct {
	r, c       int
	lastR      int
	lastC      int
	cell       *Cell
	st         *Style
	x, y, w, h float64
	merged     bool
}

// units calls fn for every cell or merge whose top-left cell lies in the
// region, and every merge that starts before it and reaches into it,
// rows then columns, hidden rows and columns left out. It calls row before
// each row that prints and ends when that returns false. It may leave out a
// cell that draws nothing: one the file does not hold, of a plain style.
func (b *pageBuilder) units(rg *region, row func() bool, fn func(u *unit)) {
	g := b.g
	seen := map[[2]int]bool{}
	styled := b.styledCols(rg)
	for r := rg.rows.first; r <= rg.rows.last; r++ {
		if g.rowHidden(r) {
			continue
		}
		if !row() {
			return
		}
		for c := range b.drawnCols(rg, r, styled) {
			if g.colHidden(c) {
				continue
			}
			r0, c0 := r, c
			if tl, ok := g.covers.covering(r, c); ok {
				r0, c0 = tl[0], tl[1]
				if seen[tl] || (r0 >= rg.rows.first && c0 >= rg.cols.first) {
					continue
				}
				seen[tl] = true
			}
			u := unit{r: r0, c: c0, lastR: r0, lastC: c0}
			if m, ok := g.merges[[2]int{r0, c0}]; ok {
				u.lastR, u.lastC, u.merged = m.LastRow, m.LastColumn, true
			}
			u.cell = g.cell(r0, c0)
			u.st = g.style(r0, c0, u.cell)
			u.x, u.y = rg.left(g, c0, u.lastC), rg.y(g, r0)
			u.w, u.h = g.spanW(c0, u.lastC), g.spanH(r0, u.lastR)
			fn(&u)
		}
	}
}

// styledCols returns the columns of the region, rising, whose own style paints
// an empty cell.
func (b *pageBuilder) styledCols(rg *region) []int {
	var out []int
	for c := rg.cols.first; c <= rg.cols.last; c++ {
		if col := b.g.column(c); visible(&b.doc.Default) || col != nil && visible(col.Style) {
			out = append(out, c)
		}
	}
	return out
}

// drawnCols returns the columns of the region, rising, whose cell in row r may
// draw something: those of styled and those of the cells the file holds, or all
// of them where the row's style, a merge or a conditional format reaches the
// row.
func (b *pageBuilder) drawnCols(rg *region, r int, styled []int) iter.Seq[int] {
	g := b.g
	row := g.rows[r]
	none := func(int) bool { return false }
	return func(yield func(int) bool) {
		if row != nil && visible(row.Style) || !g.merged.holding(r, none) || g.cond != nil && !g.cond.byRow.holding(r, none) {
			for c := rg.cols.first; c <= rg.cols.last; c++ {
				if !yield(c) {
					return
				}
			}
			return
		}
		var cells []Cell
		if row != nil {
			cells = row.Cells
		}
		i := sort.Search(len(cells), func(i int) bool { return cells[i].Column >= rg.cols.first })
		styled := styled
		for {
			c := rg.cols.last + 1
			if i < len(cells) {
				c = min(c, cells[i].Column)
			}
			if len(styled) > 0 {
				c = min(c, styled[0])
			}
			if c > rg.cols.last || !yield(c) {
				return
			}
			for i < len(cells) && cells[i].Column == c {
				i++
			}
			if len(styled) > 0 && styled[0] == c {
				styled = styled[1:]
			}
		}
	}
}
