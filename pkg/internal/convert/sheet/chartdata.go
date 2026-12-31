package sheet

import (
	"context"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// ChartValues returns the values of the cells of sh in the range rg, row
// by row, as the points of a chart series whose file holds no cache: a
// number or a boolean as a number, a string or an error as its text, and
// an absent cell as an empty point. A range that runs to the sheet's last
// row ends at the last row the sheet lists.
//
// The memory budget of ctx is charged [ChartValueCost] a value before it is
// read, for as long as the workbook is converted; a range the budget cannot
// hold reads none, and the refusal stops the conversion. Once ctx is done it
// returns nil.
func ChartValues(ctx context.Context, sh *Sheet, rg Range) []chart.Value {
	return chartValues(ctx, sh, rg, false)
}

// ChartVisibleValues returns the values of the cells of sh in the range
// rg as [ChartValues] does, leaving out the cells of hidden rows and
// columns: the points of a chart that plots visible cells alone
// (ECMA-376 Part 1, 21.2.2.143 plotVisOnly).
func ChartVisibleValues(ctx context.Context, sh *Sheet, rg Range) []chart.Value {
	return chartValues(ctx, sh, rg, true)
}

// ChartValueCost is what one value a chart reads from the cells costs the
// conversion's budget, as the chart readers charge the values of a cache:
// the value, 32 bytes on a 64-bit platform, and what drawing its point
// holds while the chart is drawn.
const ChartValueCost = 64

// ReleaseChartValues gives back what [ChartValues] charged for v, for a
// caller that keeps none of it.
func ReleaseChartValues(mem *limits.Budget, v []chart.Value) []chart.Value {
	mem.Release(int64(len(v)) * ChartValueCost)
	return v
}

// chartValueChunk is how many values are charged, and how many rows walked,
// between two checks of the context.
const chartValueChunk = 4096

// chartValues returns the values of the cells of sh in rg, row by row,
// without those of hidden rows and columns when visible is set.
//
// A range can name every row and column of a sheet, so a stretch of
// unlisted hidden rows, or a hidden column range, is passed over in one
// step, the row's cells are walked once as the columns rise, and the first
// row is found by search. A range of hidden columns alone is left before
// its rows, so the work is bounded by the values returned and the rows and
// columns sh lists.
func chartValues(ctx context.Context, sh *Sheet, rg Range, visible bool) []chart.Value {
	if rg.LastRow >= maxRows-1 {
		last := -1
		if n := len(sh.Rows); n > 0 {
			last = sh.Rows[n-1].Index
		}
		rg.LastRow = min(rg.LastRow, max(last, rg.FirstRow))
	}
	if visible && !columnShown(sh.Columns, rg.FirstColumn, rg.LastColumn) {
		return nil
	}
	mem := limits.BudgetFrom(ctx)
	var out []chart.Value
	paid, chunk := 0, chartValueChunk
	if n := int64(rg.LastRow-rg.FirstRow+1) * int64(rg.LastColumn-rg.FirstColumn+1); n < int64(chunk) {
		chunk = max(int(n), 1) // fits int: under chartValueChunk
	}
	next := sort.Search(len(sh.Rows), func(i int) bool { return sh.Rows[i].Index >= rg.FirstRow })
	walked := 0
	for ri := rg.FirstRow; ri <= rg.LastRow; ri++ {
		if walked++; walked%chartValueChunk == 0 && ctx.Err() != nil {
			return nil
		}
		for next < len(sh.Rows) && sh.Rows[next].Index < ri {
			next++
		}
		var row *Row
		if next < len(sh.Rows) && sh.Rows[next].Index == ri {
			row = &sh.Rows[next]
		}
		if visible && row == nil && sh.UnlistedRowsHidden {
			if next == len(sh.Rows) {
				break
			}
			// The rows up to the next listed one are hidden too.
			ri = sh.Rows[next].Index - 1
			continue
		}
		if visible && row != nil && row.Hidden {
			continue
		}
		col, at := 0, 0
		for c := rg.FirstColumn; c <= rg.LastColumn; c++ {
			if visible && columnHidden(sh.Columns, c, &col) {
				// The rest of the hidden range is hidden too.
				c = max(c, min(sh.Columns[col].Last, rg.LastColumn))
				continue
			}
			if len(out) == paid {
				if ctx.Err() != nil || !mem.Take(int64(chunk), ChartValueCost, "chart data") {
					return nil
				}
				paid += chunk
			}
			out = append(out, chartValue(cellAt(row, c, &at)))
		}
	}
	mem.Release(int64(paid-len(out)) * ChartValueCost)
	return out
}

// cellAt returns the cell of row at column col, nil for none or a nil
// row, searching row's cells, sorted by column, from *at and moving *at
// forward, so rising columns walk them once.
func cellAt(row *Row, col int, at *int) *Cell {
	if row == nil {
		return nil
	}
	for *at < len(row.Cells) && row.Cells[*at].Column < col {
		*at++
	}
	if *at < len(row.Cells) && row.Cells[*at].Column == col {
		return &row.Cells[*at]
	}
	return nil
}

// columnHidden reports whether column c lies in a hidden range of cols,
// sorted by First; *at is where the search starts and is moved forward,
// so rising columns walk the ranges once.
func columnHidden(cols []Column, c int, at *int) bool {
	for *at < len(cols) && cols[*at].Last < c {
		*at++
	}
	return *at < len(cols) && cols[*at].First <= c && cols[*at].Hidden
}

// columnShown reports whether one of the columns first to last is not hidden.
func columnShown(cols []Column, first, last int) bool {
	at := 0
	for c := first; c <= last; c++ {
		if !columnHidden(cols, c, &at) {
			return true
		}
		c = max(c, cols[at].Last)
	}
	return false
}

// ChartFormat returns the number format of the first cell of rg in sh,
// the format of the source data a chart's axis linked to its source
// shows (ECMA-376 Part 1, 21.2.2.121 numFmt, sourceLinked): the cell's
// own style's, else its row's, else its column's, else def's; "" for
// General. A style's [Style.ChartFormat] takes over its Format.
func ChartFormat(sh *Sheet, def *Style, rg Range) string {
	st := def
	i := sort.Search(len(sh.Rows), func(i int) bool { return sh.Rows[i].Index >= rg.FirstRow })
	var row *Row
	if i < len(sh.Rows) && sh.Rows[i].Index == rg.FirstRow {
		row = &sh.Rows[i]
	}
	cols := sh.Columns
	j := sort.Search(len(cols), func(j int) bool { return cols[j].Last >= rg.FirstColumn })
	switch c := rowCell(row, rg.FirstColumn); {
	case c != nil && c.Style != nil:
		st = c.Style
	case row != nil && row.Style != nil:
		st = row.Style
	case j < len(cols) && cols[j].First <= rg.FirstColumn && cols[j].Style != nil:
		st = cols[j].Style
	}
	if st == nil {
		return ""
	}
	if st.ChartFormat != "" {
		return st.ChartFormat
	}
	return st.Format
}

// rowCell returns the cell of row at column col, nil for none or a nil
// row.
func rowCell(row *Row, col int) *Cell {
	if row == nil {
		return nil
	}
	for i := range row.Cells {
		if row.Cells[i].Column == col {
			return &row.Cells[i]
		}
		if row.Cells[i].Column > col {
			break
		}
	}
	return nil
}

// chartValue turns a cell's value into a chart point.
func chartValue(c *Cell) chart.Value {
	if c == nil {
		return chart.Value{}
	}
	switch c.Value.Kind {
	case Number, Bool:
		return chart.Num(c.Value.Number)
	case Text, Error:
		return chart.Value{Kind: chart.Text, Text: c.Value.Text}
	case Empty:
	}
	return chart.Value{}
}
