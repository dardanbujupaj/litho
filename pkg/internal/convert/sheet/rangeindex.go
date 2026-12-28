package sheet

import (
	"hash/maphash"
	"math"
	"strconv"
	"strings"
)

// maxIndexedCells caps the cells the [rangeIndex] of one conversion hold
// together, and indexedCellCost is what one costs the conversion's budget,
// with its share of the map. A range past the cap is walked.
const (
	maxIndexedCells = 1 << 19
	indexedCellCost = 40
)

// maxIndexedNumber is the largest whole number a criterion looks up in a
// [rangeIndex]: below it the numbers that compare equal to it have its first
// 12 digits.
const maxIndexedNumber = 1e11

// rangeIndex holds where the values of a range are, so that a column of SUMIF
// over one table finds its rows without reading the table for each.
type rangeIndex struct {
	seed maphash.Seed
	// lists holds, by the hash of a value's key ([indexKey]), the first and
	// the last of the cells that have it, linked in the order of the range.
	lists map[uint64][2]int32
	cells []indexedCell
}

// indexedCell is a cell of a [rangeIndex]: its place in the range and the
// index of the next one of its list, -1 for the last.
type indexedCell struct{ row, column, next int32 }

// indexKey returns the key the value v is found by: a text in lower case, the
// first 12 digits of a number, also for a text that types one. Two values that
// compare equal have one key, unless a number is past [maxIndexedNumber].
func indexKey(v Value) (string, bool) {
	n := v.Number
	switch v.Kind {
	case Text:
		var ok bool
		if n, ok = typedNumber(v.Text); !ok {
			return "t" + strings.ToLower(v.Text), true
		}
	case Number:
	case Empty, Bool, Error:
		return "", false
	}
	return "n" + strconv.FormatFloat(n+0, 'g', 12, 64), true
}

// indexed reports whether the cells that answer c are found by the key of its
// value.
func (c *criterion) indexed() bool {
	if c.op != "=" || c.blank || c.pattern != nil {
		return false
	}
	return c.v.Kind == Text || c.v.Kind == Number && c.v.Number == math.Trunc(c.v.Number) && math.Abs(c.v.Number) < maxIndexedNumber
}

// index returns the index of the cells of in, nil when it is not to have one:
// read for the first time, short, past the cap, or holding a formula without a
// result or whose evaluation is not over.
func (e *formulaEval) index(in *frange, depth int) *rangeIndex {
	kept, met := e.indexes[*in]
	switch {
	case !met:
		if e.indexes == nil {
			e.indexes = map[frange]*rangeIndex{}
		}
		e.indexes[*in] = nil
		return nil
	case kept != nil || e.notIndexed[*in]:
		return kept
	}
	x := &rangeIndex{seed: maphash.MakeSeed(), lists: map[uint64][2]int32{}}
	bound, full, held := e.bound, false, e.arrayBytes
	e.eachCell(in, depth, func(v fval) bool {
		key, ok := indexKey(v.v)
		if !ok {
			return true
		}
		if full = e.indexedCells+len(x.cells) >= maxIndexedCells; full {
			return false
		}
		if e.worked(len(key)); len(x.cells)%keptSteps == 0 && !e.hold(keptSteps*indexedCellCost) {
			return false
		}
		h, at := maphash.String(x.seed, key), int32(len(x.cells))                                                           //nolint:gosec // at most maxIndexedCells
		x.cells = append(x.cells, indexedCell{int32(v.row - 1 - in.rg.FirstRow), int32(v.col - 1 - in.rg.FirstColumn), -1}) //nolint:gosec // a place in a sheet
		list, ok := x.lists[h]
		if ok {
			x.cells[list[1]].next = at
		} else {
			list[0] = at
		}
		list[1] = at
		x.lists[h] = list
		return true
	})
	if e.deep != nil || e.err != nil {
		e.give(e.arrayBytes - held)
		return nil
	}
	if full || e.bound != bound || len(x.cells) < keptSteps {
		e.give(e.arrayBytes - held)
		if e.notIndexed == nil {
			e.notIndexed = map[frange]bool{}
		}
		e.notIndexed[*in] = true
		return nil
	}
	// It stays charged for the formulas after.
	e.arrayBytes = held
	e.indexedCells += len(x.cells)
	e.indexes[*in] = x
	return x
}

// eachIndexed calls fn with the place, in their range, of each cell x finds by
// the key of v, until fn returns false.
func (e *formulaEval) eachIndexed(x *rangeIndex, v Value, fn func(row, column int) bool) {
	key, _ := indexKey(v)
	list, ok := x.lists[maphash.String(x.seed, key)]
	if !ok {
		return
	}
	for i := list[0]; i >= 0 && e.live(); i = x.cells[i].next {
		if !fn(int(x.cells[i].row), int(x.cells[i].column)) {
			return
		}
	}
}

// lookup returns the condition of conds whose cells an index finds, with that
// index, nil for none.
func (p *fparser) lookup(conds []condition) (*condition, *rangeIndex) {
	for i := range conds {
		if !conds[i].indexed() {
			continue
		}
		if x := p.e.index(conds[i].in, p.depth); x != nil || p.e.deep != nil || p.e.err != nil {
			return &conds[i], x
		}
	}
	return nil, nil
}
