package sheet

import (
	"math"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// textNeed returns the function that measures the room a text cell
// needs on one line: its text's width, its padding and its indent; 0 for
// a cell that does not overflow (a number, a wrapped, shrunk, filled or
// justified text), as Calc's ScColumn::GetNeededSize measures it for the
// print range. Under Calc's rules an unwrapped turned text needs the
// width of its upright bounding box and its padding; Excel's turned text
// needs none.
//
// # Corpus evidence
//
//   - probe, ods: a text 206 points long in a 30 mm column B before empty
//     columns of 30 mm (C) and 22.58 mm (D), turned 15, 30, 330 and 345
//     degrees under start and the general alignment, prints columns A to
//     D; turned 45, 60 and 300 degrees, or 15 to 60 degrees centred, A to
//     C; turned 75 or 90 degrees, or under end, A and B.
func (b *builder) textNeed(g *grid) func(r, c int, cell *Cell) float64 {
	pb := &pageBuilder{builder: b, g: g}
	return func(r, c int, cell *Cell) float64 {
		if cell == nil || cell.Value.Kind != Text {
			return 0
		}
		st := g.style(r, c, cell)
		switch {
		case st.Align.Wrap, st.Align.Shrink, st.Align.Stacked:
			return 0
		case st.Align.Rotation != 0 && g.doc.ExcelRules:
			return 0
		case st.Align.Horizontal == HJustify, st.Align.Horizontal == HDistributed, st.Align.Horizontal == HFill:
			return 0
		}
		u := &unit{r: r, c: c, lastR: r, lastC: c, cell: cell, st: st, w: g.colWidth(c), h: g.rowHeight(r)}
		d, ok := pb.display(u, true)
		if !ok || d.wrap {
			return 0
		}
		pad := d.padding[css.Left] + d.padding[css.Right]
		if st.Align.Rotation != 0 {
			a := st.Align.Rotation * math.Pi / 180
			h := float64(pb.m.lineHeight(d.font) * float64(1+strings.Count(d.text, "\n")))
			return float64(d.textW*math.Abs(detmath.Cos(a))) + float64(h*math.Abs(detmath.Sin(a))) + pad
		}
		return d.textW + pad + min(max(st.Align.Indent, 0), maxSide)
	}
}

// textWidthDPI is the resolution Calc measures a cell's text at for its
// print range, whose width in pixels it keeps in 16 bits
// (ScColumn::SetTextWidth): a wider text's width wraps around.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: LibreOffice prints sc/cell-value.xlsx, a
//     10,987-point text in D3 of 64.8-point columns on A4 at 7 columns a
//     page, on 8 pages, its print range ending 3,122 points past the
//     text's start: 91,555 pixels at 600 dpi wrapped to 26,019.
const textWidthDPI = 600

// textWidthCache returns the width w in points as Calc's cache of text
// widths keeps it: in whole pixels at textWidthDPI, modulo 2^16. Excel's
// print range takes the width as it is.
func textWidthCache(w float64) float64 {
	px := int64(w * textWidthDPI / 72)
	return float64(px&0xffff) * 72 / textWidthDPI
}

// overflowCost is what the reach of one text cell costs the conversion's
// budget: its entry in the grid's index of them.
const overflowCost = 64

// overflowEnd returns the last column the text of the cell at (r, c)
// reaches into the empty cells right of it, c itself when it reaches none
// (ScTable::MaybeAddExtraColumn): the room the text misses in its column,
// half of it when centred, none when aligned right, taken from the next
// columns while they hold no value.
func (g *grid) overflowEnd(r, c int, cell *Cell) int {
	if g.need == nil || hasContent(g.cell(r, c+1)) {
		return c
	}
	if end, ok := g.overflows[[2]int{r, c}]; ok {
		return end
	}
	if !limits.BudgetFrom(g.ctx).Take(1, overflowCost, "overflowing cells") {
		return c // the refusal stops the conversion
	}
	end := g.reach(r, c, cell)
	g.overflows[[2]int{r, c}] = end
	return end
}

// reach measures how far the text of the cell at (r, c) overflows, as
// overflowEnd says.
func (g *grid) reach(r, c int, cell *Cell) int {
	need := g.need(r, c, cell)
	if !g.doc.ExcelRules {
		need = textWidthCache(need)
	}
	missing := need - g.colWidth(c)
	if missing <= epsilon {
		return c
	}
	switch g.style(r, c, cell).Align.Horizontal {
	case HCenter, HCenterContinuous:
		missing /= 2
	case HRight:
		if !g.sh.RightToLeft {
			return c
		}
	case HGeneral, HLeft, HFill, HJustify, HDistributed:
		if g.sh.RightToLeft {
			return c
		}
	}
	end := c
	for missing > epsilon && end+1 < g.colEnd {
		if hasContent(g.cell(r, end+1)) {
			break
		}
		end++
		missing -= g.colWidth(end)
		if missing > epsilon {
			end = g.emptyRun(r, end, 1)
		}
	}
	return end
}

// extendPrint returns the last column the text of the visible cells in
// columns [0, last] and rows [first, lastRow] reaches, at least last
// (ScTable::ExtendPrintArea).
func (g *grid) extendPrint(last, firstRow, lastRow int) int {
	end := last
	i := sort.SearchInts(g.rowOrder, firstRow)
	for ; i < len(g.rowOrder) && g.rowOrder[i] <= lastRow; i++ {
		ri := g.rowOrder[i]
		row := g.rows[ri]
		if row.Hidden {
			continue
		}
		// The text of a cell stops at the next one that holds something, so
		// only that of the last such cell may run past the column last.
		k := sort.Search(len(row.Cells), func(k int) bool { return row.Cells[k].Column > last }) - 1
		for k >= 0 && !hasContent(&row.Cells[k]) {
			k--
		}
		if k < 0 {
			continue
		}
		cell := &row.Cells[k]
		if cell.Column < 0 || g.colHidden(cell.Column) || cell.Value.Kind != Text {
			continue
		}
		end = max(end, g.overflowEnd(ri, cell.Column, cell))
	}
	return end
}
