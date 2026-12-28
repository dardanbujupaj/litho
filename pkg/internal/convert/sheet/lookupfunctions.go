package sheet

import (
	"math"
	"sort"
	"strings"
)

// lookupFunctions are the functions that look a value up in cells.
var lookupFunctions = map[string]bool{
	"HLOOKUP": true, "LOOKUP": true, "MATCH": true, "VLOOKUP": true, "XLOOKUP": true, "XMATCH": true,
}

// cells are the cells a value is looked up in: those of a range, or the elements
// of an array at the same place of a sheet of their own.
type cells struct {
	frange
	arr *array
}

// cellsOf returns the cells of v, false for a value that is none.
func cellsOf(v fval) (cells, bool) {
	if v.arr != nil {
		return cells{frange{rg: Range{LastRow: v.arr.rows - 1, LastColumn: v.arr.columns - 1}}, v.arr}, true
	}
	at, ok := v.ref()
	return cells{frange: at}, ok
}

// cell returns the value at the row r and the column c of in.
func (p *fparser) cell(in *cells, r, c int) fval {
	if in.arr != nil {
		return in.arr.at(in.rg.FirstRow+r, in.rg.FirstColumn+c)
	}
	return p.e.cellIn(&in.frange, r, c, p.depth)
}

// eachIn calls fn with each cell of in that holds something and its place, until
// fn returns false.
func (p *fparser) eachIn(in *cells, fn func(v fval) bool) {
	if in.arr == nil {
		p.e.eachCell(&in.frange, p.depth, fn)
		return
	}
	for r := in.rg.FirstRow; r <= in.rg.LastRow; r++ {
		for c := in.rg.FirstColumn; c <= in.rg.LastColumn; c++ {
			v := in.arr.at(r, c)
			v.row, v.col, v.sheet = r+1, c+1, 0
			if !p.e.live() || !fn(v) {
				return
			}
		}
	}
}

// lookupFunction computes the function fn of [lookupFunctions] of args (ECMA-376
// Part 1, 18.17.7; ODF 1.3 Part 4); false for arguments it does not read.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 finds, in the cells 1, 2, 2, 5, 9, k
//     and K2, the first 2 for VLOOKUP(2,…,FALSE), the last one without the
//     fourth argument, k for "K" and for "k*", and K2 for "?2".
func (p *fparser) lookupFunction(fn string, args []fval) (fval, bool) {
	v, ok := p.lookedUp(fn, args)
	return v, ok && p.e.deep == nil && p.e.err == nil
}

// lookedUp is lookupFunction for an evaluation that did not stop.
func (p *fparser) lookedUp(fn string, args []fval) (fval, bool) {
	if len(args) < 2 || args[0].multiple() {
		return fval{}, false
	}
	x := args[0].v
	if x.Kind == Error {
		return fval{v: x}, true
	}
	in, ok := cellsOf(args[1])
	if !ok {
		return fval{}, false
	}
	a := &arguments{e: p.e, list: args}
	rows, columns := in.size()
	// line returns the row or the column of in numbered n, from 0.
	line := func(row bool, n int) cells {
		at := in
		if row {
			at.rg.FirstRow, at.rg.LastRow = in.rg.FirstRow+n, in.rg.FirstRow+n
		} else {
			at.rg.FirstColumn, at.rg.LastColumn = in.rg.FirstColumn+n, in.rg.FirstColumn+n
		}
		return at
	}
	switch fn {
	case "VLOOKUP", "HLOOKUP":
		if len(args) < 3 || len(args) > 4 {
			return fval{}, false
		}
		across := fn == "HLOOKUP"
		n, near := a.whole(2, 0), a.truth(3, true)
		size := columns
		if across {
			size = rows
		}
		switch {
		case n < 1:
			a.fail(errValue)
		case n > float64(size):
			a.fail(errRef)
		}
		if a.refused || a.failed != nil {
			return a.outcome()
		}
		var at int
		var ok bool
		if near {
			at, ok = p.match(x, line(across, 0), 1)
		} else {
			at, ok = p.place(x, line(across, 0), true)
		}
		return p.cellAt(line(across, int(n)-1), at, ok) // fits int: at most the size
	case "LOOKUP":
		if len(args) > 3 {
			return fval{}, false
		}
		across := columns > rows
		from, to := line(across, 0), line(across, size(across, rows, columns)-1)
		if len(args) == 3 {
			if rows > 1 && columns > 1 {
				return fval{}, false
			}
			if to, ok = cellsOf(args[2]); !ok {
				return fval{}, false
			}
		}
		at, ok := p.match(x, from, 1)
		return p.cellAt(to, at, ok)
	case "MATCH":
		kind := a.whole(2, 1)
		if a.refused || a.failed != nil {
			return a.outcome()
		}
		if len(args) > 3 {
			return fval{}, false
		}
		var at int
		if kind == 0 {
			at, ok = p.place(x, in, true)
		} else {
			at, ok = p.match(x, in, int(max(-1, min(kind, 1)))) // fits int: -1, 0 or 1
		}
		return found(at), ok
	}
	return p.extendedLookup(fn, x, in, a)
}

// size returns the number of rows, or of columns.
func size(across bool, rows, columns int) int {
	if across {
		return rows
	}
	return columns
}

// outcome is the result of a call whose arguments are an error or are not read.
func (a *arguments) outcome() (fval, bool) {
	if a.refused || a.failed == nil {
		return fval{}, false
	}
	return fval{v: *a.failed}, true
}

// found returns the place at as the value of a formula, #N/A for none.
func found(at int) fval {
	if at == 0 {
		return errorValue(errNA)
	}
	return numberValue(float64(at))
}

// extendedLookup computes XLOOKUP and XMATCH: the first cell of in that equals
// x, the last one when the search goes backwards, else, when the match mode
// says so, the next smaller or larger value.
func (p *fparser) extendedLookup(fn string, x Value, in cells, a *arguments) (fval, bool) {
	rows, columns := in.size()
	if rows > 1 && columns > 1 {
		return fval{}, false
	}
	first := 2
	if fn == "XLOOKUP" {
		first = 4
	}
	mode, search := a.whole(first, 0), a.whole(first+1, 1)
	if a.failed != nil || a.refused {
		return a.outcome()
	}
	if len(a.list) > first+2 || math.Abs(search) < 1 || math.Abs(search) > 2 || mode < -1 || mode > 2 {
		return fval{}, false
	}
	var at int
	var ok bool
	if mode == 0 && search > 0 || mode == 2 && search == 1 {
		at, ok = p.place(x, in, mode == 2)
	} else {
		at, ok = p.nearest(x, in, int(mode), search < 0) // fits int: checked above
	}
	switch {
	case !ok:
		return fval{}, false
	case fn == "XMATCH":
		return found(at), true
	case at == 0 && len(a.list) > 3 && (a.list[3].v.Kind != Empty || a.list[3].row > 0):
		return a.list[3], !a.list[3].multiple()
	case at == 0:
		return errorValue(errNA), true
	case len(a.list) < 3:
		return fval{}, false
	}
	out, ok := a.list[2].ref()
	if !ok {
		return fval{}, false
	}
	h, w := out.size()
	switch {
	case rows > 1 || columns == 1 && h == 1:
		if h != rows {
			return errorValue(errValue), true
		}
		out.rg.FirstRow += at - 1
		return p.reference(out.sheet, out.rg.FirstRow, out.rg.FirstColumn, out.rg.FirstRow, out.rg.LastColumn), true
	case w != columns:
		return errorValue(errValue), true
	}
	out.rg.FirstColumn += at - 1
	return p.reference(out.sheet, out.rg.FirstRow, out.rg.FirstColumn, out.rg.LastRow, out.rg.FirstColumn), true
}

// cellAt returns the value of the cell at the place at, from 1, of the row or
// the column in, #N/A for the place 0; false when ok is.
func (p *fparser) cellAt(in cells, at int, ok bool) (fval, bool) {
	if !ok {
		return fval{}, false
	}
	if at == 0 {
		return errorValue(errNA), true
	}
	r, c := at-1, 0
	if in.rg.FirstRow == in.rg.LastRow {
		r, c = 0, at-1
	}
	if in.arr != nil && (in.rg.FirstRow+r > in.rg.LastRow || in.rg.FirstColumn+c > in.rg.LastColumn) {
		// The array of the results is shorter than the one searched.
		return errorValue(errNA), true
	}
	if in.rg.FirstRow+r >= maxRows || in.rg.FirstColumn+c >= maxColumns {
		return errorValue(errRef), true
	}
	return p.cell(&in, r, c), true
}

// placeOf returns the place, from 1, of the cell of v in the row or the
// column in.
func placeOf(v fval, in cells) int {
	return v.row - in.rg.FirstRow + v.col - 1 - in.rg.FirstColumn
}

// equals reports whether v, the value of a cell, is the one x looked up: of
// its kind, but for Calc, to which a text that types a number is that number
// too.
func (e *formulaEval) equals(v, x Value) bool {
	if v.Kind != x.Kind {
		if e.doc.ExcelRules || v.Kind != Number || x.Kind != Text {
			return false
		}
		n, ok := typedNumber(x.Text)
		if !ok {
			return false
		}
		x = Value{Kind: Number, Number: n}
	}
	return e.compare("=", v, x).v.Number != 0
}

// place returns the place, from 1, of the first cell of in, one row or column,
// that equals x, 0 for none, x standing for the texts it matches when wild is
// set and it holds a wildcard. It is false for a text Calc may read as a
// pattern. An empty value is looked up as 0.
func (p *fparser) place(x Value, in cells, wild bool) (int, bool) {
	if in.rg.FirstRow != in.rg.LastRow && in.rg.FirstColumn != in.rg.LastColumn {
		return 0, true
	}
	if x.Kind == Empty {
		x = Value{Kind: Number}
	}
	holds := func(v Value) bool { return p.e.equals(v, x) }
	if wild && x.Kind == Text && p.e.special(x.Text) {
		if !p.e.doc.ExcelRules {
			return 0, false
		}
		pattern := []rune(strings.ToLower(x.Text))
		holds = func(v Value) bool { return v.Kind == Text && p.e.like(v.Text, pattern) }
	} else if c := (criterion{op: "=", v: x}); in.arr == nil && c.indexed() {
		index := p.e.index(&in.frange, p.depth)
		if p.e.deep != nil || p.e.err != nil {
			return 0, false
		}
		if index != nil {
			at := 0
			p.e.eachIndexed(index, x, func(r, c int) bool {
				if v := p.cell(&in, r, c); p.e.deep == nil && holds(v.v) {
					at = r + c + 1
				}
				return at == 0 && p.e.deep == nil
			})
			return at, true
		}
	}
	at := 0
	p.eachIn(&in, func(v fval) bool {
		if holds(v.v) {
			at = placeOf(v, in)
		}
		return at == 0
	})
	return at, true
}

// nearest returns the place, from 1, of a cell of in that equals x, or else of
// the largest one under it when mode is -1 and of the smallest one over it when
// it is 1, 0 for none: the first, or the last when last is set.
func (p *fparser) nearest(x Value, in cells, mode int, last bool) (int, bool) {
	if x.Kind == Empty {
		x = Value{Kind: Number}
	}
	if mode == 2 {
		if p.e.special(x.Text) {
			return 0, false
		}
		mode = 0
	}
	at, exact := 0, false
	var best Value
	p.eachIn(&in, func(v fval) bool {
		switch {
		case p.e.equals(v.v, x):
			if !exact || last {
				at, exact = placeOf(v, in), true
			}
			return last
		case exact || mode == 0 || v.v.Kind != x.Kind:
			return true
		}
		// past compares a cell with x, and closer with the best one.
		past, closer := "<", ">"
		if mode > 0 {
			past, closer = ">", "<"
		}
		if p.e.compare(past, v.v, x).v.Number == 0 {
			return true
		}
		if at == 0 || p.e.compare(closer, v.v, best).v.Number != 0 || last && p.e.compare("=", v.v, best).v.Number != 0 {
			at, best = placeOf(v, in), v.v
		}
		return true
	})
	return at, true
}

// match returns the place, counted from 1, of the value x in the cells of
// in, one row or column of them, 0 for none (ECMA-376 Part 1, 18.17.7,
// MATCH): in cells that rise when kind is positive and fall when it is
// negative, the last that is not past x. A cell of another type than x is
// passed over. It is false for the empty value.
//
// The search halves the cells that rise, as Excel does, whose answer in cells
// that do not rise depends on it.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx, saved by Excel,
//     finds "STRING" in the headers INTEGRAL, DOUBLE, BLANK, STRING, REF and
//     AREA (rows), and 534 in 0, 1, 2, 534, 9999999999, -9999999999, -534, -2
//     and -1.
func (p *fparser) match(x Value, in cells, kind int) (int, bool) {
	if x.Kind == Empty {
		return 0, false
	}
	if in.rg.FirstRow != in.rg.LastRow && in.rg.FirstColumn != in.rg.LastColumn {
		return 0, true
	}
	if kind < 0 {
		n, known := 0, true
		p.eachIn(&in, func(v fval) bool {
			if v.v.Kind != x.Kind {
				return true
			}
			if c := p.e.compare("<", v.v, x); c.v.Number != 0 {
				// Calc goes on in cells that do not fall.
				known = n > 0 || p.e.doc.ExcelRules
				return false
			}
			n = placeOf(v, in)
			return true
		})
		return n, known
	}
	var g *grid
	if in.arr == nil {
		if in.sheet < 0 || in.sheet >= len(p.e.grids) || p.e.grids[in.sheet] == nil {
			return 0, true
		}
		g = p.e.grids[in.sheet]
	}
	// The search goes from the place first to end, among the rows of a range
	// that hold something, its columns, or the elements of an array.
	down := in.rg.FirstRow != in.rg.LastRow
	first, end := in.rg.FirstColumn, in.rg.LastColumn+1
	if g == nil {
		if down {
			first, end = in.rg.FirstRow, in.rg.LastRow+1
		}
	} else if down {
		first, end = sort.SearchInts(g.rowOrder, in.rg.FirstRow), sort.SearchInts(g.rowOrder, in.rg.LastRow+1)
	} else if row := g.rows[in.rg.FirstRow]; row == nil || len(row.Cells) == 0 {
		return 0, true
	} else {
		end = min(end, row.Cells[len(row.Cells)-1].Column+1)
	}
	at := func(i int) int {
		switch {
		case down && g != nil:
			return g.rowOrder[i] - in.rg.FirstRow
		case down:
			return i - in.rg.FirstRow
		}
		return i - in.rg.FirstColumn
	}
	n := 0
	// out is what a cell the search does not go past compares by: once one
	// equals x, only its equals are not.
	out := ">"
	for first < end {
		mid := first + (end-first-1)/2
		// next is the first cell of the kind of x from the middle on.
		next, past := mid, false
		for ; next < end; next++ {
			if !p.e.live() {
				return 0, false
			}
			r, c := at(next), 0
			if !down {
				r, c = 0, r
			}
			p.e.reads++
			v := p.cell(&in, r, c)
			if p.e.deep != nil {
				return 0, false
			}
			if v.v.Kind == x.Kind {
				if past = p.e.compare(out, v.v, x).v.Number != 0; !past && p.e.compare("=", v.v, x).v.Number != 0 {
					out = "<>"
				}
				break
			}
		}
		if next == end || past {
			end = mid
			continue
		}
		n, first = at(next)+1, next+1
	}
	return n, true
}
