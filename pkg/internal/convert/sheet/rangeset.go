package sheet

import (
	"cmp"
	"context"
	"iter"
	"slices"
	"sort"
)

// rangeSet is the ranges of a conditional format, asked cell by cell whether
// they hold it.
type rangeSet struct {
	// all are the ranges in the order the file lists them, box the smallest
	// one over them.
	all []Range
	box Range
	// byRow finds the ranges that hold a row, made past fewRanges.
	byRow rowIndex
}

// rowIndex finds the ranges of a list that hold a row, or a column given as
// one, in time of their count: an interval tree, the root of each part of spans
// its middle.
type rowIndex struct {
	// spans are the rows of the ranges, by rising first row.
	spans []rowSpan
}

// rowSpan is the rows of a range of a [rowIndex], at its place in the list,
// with the last row it or a range under it in the tree reaches.
type rowSpan struct {
	first, last, reach int
	at                 int
}

// newRowIndex returns the index of the n ranges that rows gives.
func newRowIndex(n int, rows func(int) Range) rowIndex {
	x := rowIndex{spans: make([]rowSpan, n)}
	for i := range x.spans {
		rg := rows(i)
		x.spans[i] = rowSpan{first: rg.FirstRow, last: rg.LastRow, at: i}
	}
	slices.SortFunc(x.spans, func(a, b rowSpan) int { return cmp.Or(a.first-b.first, a.at-b.at) })
	reachOf(x.spans)
	return x
}

// reachOf sets how far each range of a tree reaches, and returns its root's.
func reachOf(spans []rowSpan) int {
	if len(spans) == 0 {
		return -1
	}
	mid := len(spans) / 2
	root := &spans[mid]
	root.reach = max(root.last, reachOf(spans[:mid]), reachOf(spans[mid+1:]))
	return root.reach
}

// holding calls fn with the place of each range that holds the row r, until it
// returns false, and reports whether it never did.
func (x rowIndex) holding(r int, fn func(at int) bool) bool {
	spans := x.spans
	for len(spans) > 0 {
		mid := len(spans) / 2
		root := &spans[mid]
		if root.reach < r {
			return true
		}
		if !(rowIndex{spans[:mid]}).holding(r, fn) {
			return false
		}
		if root.first > r {
			return true
		}
		if root.last >= r && !fn(root.at) {
			return false
		}
		spans = spans[mid+1:]
	}
	return true
}

// fewRanges is how many ranges a [rangeSet] looks through one by one.
const fewRanges = 8

// newRangeSet returns the set of ranges, clamped to a sheet, without those
// that hold no cell.
func newRangeSet(ranges []Range) rangeSet {
	s := rangeSet{box: Range{FirstRow: maxRows, FirstColumn: maxColumns, LastRow: -1, LastColumn: -1}}
	for _, rg := range ranges {
		rg = clampRange(rg)
		if rg.LastRow < rg.FirstRow || rg.LastColumn < rg.FirstColumn {
			continue
		}
		s.all = append(s.all, rg)
		s.box.FirstRow, s.box.LastRow = min(s.box.FirstRow, rg.FirstRow), max(s.box.LastRow, rg.LastRow)
		s.box.FirstColumn, s.box.LastColumn = min(s.box.FirstColumn, rg.FirstColumn), max(s.box.LastColumn, rg.LastColumn)
	}
	if len(s.all) <= fewRanges {
		return s
	}
	s.byRow = newRowIndex(len(s.all), func(i int) Range { return s.all[i] })
	return s
}

// contains reports a cell of the ranges.
func (s *rangeSet) contains(r, c int) bool {
	if !inRange(s.box, [2]int{r, c}) {
		return false
	}
	if len(s.all) == 1 {
		return true
	}
	if s.byRow.spans == nil {
		for _, rg := range s.all {
			if inRange(rg, [2]int{r, c}) {
				return true
			}
		}
		return false
	}
	return !s.byRow.holding(r, func(at int) bool { return !inRange(s.all[at], [2]int{r, c}) })
}

// cells returns the cells of row in the ranges, none once ctx ends.
func (s *rangeSet) cells(ctx context.Context, row *Row) iter.Seq[*Cell] {
	return func(yield func(*Cell) bool) {
		if ctx.Err() != nil {
			return
		}
		cells := row.Cells
		i := sort.Search(len(cells), func(i int) bool { return cells[i].Column >= s.box.FirstColumn })
		for ; i < len(cells) && cells[i].Column <= s.box.LastColumn; i++ {
			if s.contains(row.Index, cells[i].Column) && !yield(&cells[i]) {
				return
			}
		}
	}
}

// rangeCells returns the cells of sh in ranges, each once, row by row.
func rangeCells(ctx context.Context, sh *Sheet, ranges []Range) iter.Seq[*Cell] {
	return func(yield func(*Cell) bool) {
		s := newRangeSet(ranges)
		i := sort.Search(len(sh.Rows), func(i int) bool { return sh.Rows[i].Index >= s.box.FirstRow })
		for ; i < len(sh.Rows) && sh.Rows[i].Index <= s.box.LastRow; i++ {
			for cell := range s.cells(ctx, &sh.Rows[i]) {
				if !yield(cell) {
					return
				}
			}
		}
	}
}
