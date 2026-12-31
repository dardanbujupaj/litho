package sheet

import (
	"math"
	"strings"
)

// referenceFunctions are the functions that take or give back references,
// and read cells by their place (ECMA-376 Part 1, 18.17.7; ODF 1.3 Part 4),
// which [fparser.referenceFunction] computes.
var referenceFunctions = map[string]bool{
	"CHOOSE": true, "COLUMNS": true, "COUNTA": true, "INDEX": true,
	"INDIRECT": true, "OFFSET": true, "ROWS": true,
}

// takesArrays are those of [referenceFunctions] that take an array too.
var takesArrays = map[string]bool{"COLUMNS": true, "COUNTA": true, "INDEX": true, "ROWS": true}

// referenceFunction computes the function fn of [referenceFunctions] of
// args, an omitted one empty; false for arguments it does not read.
func (p *fparser) referenceFunction(fn string, args []fval) (fval, bool) {
	refused := func() (fval, bool) {
		if p.e.why == "" {
			p.e.why = "it calls " + fn + " with arguments litho does not read"
		}
		return fval{}, false
	}
	failed := func(code string) (fval, bool) {
		return fval{v: Value{Kind: Error, Text: code}}, true
	}
	number := func(n int) (fval, bool) {
		return fval{v: Value{Kind: Number, Number: float64(n)}}, true
	}
	if len(args) == 0 {
		return refused()
	}
	for i, a := range args {
		if a.multiple() && p.arrays && p.e.takesOne(fn, i) || a.arr != nil && !takesArrays[fn] {
			// It gives one result for each cell of the range.
			return refused()
		}
	}
	at, isRef := args[0].ref()
	// whole returns the whole part of argument i, or other when it is not
	// given: at most the cells of a column either way.
	var errV *Value
	whole := func(i, other int) int {
		if i >= len(args) || !args[i].multiple() && args[i].v.Kind == Empty && args[i].row == 0 {
			return other
		}
		x, err := numberOf(args[i])
		if err != nil {
			if errV == nil {
				errV = err
			}
			return 0
		}
		return int(math.Trunc(max(-maxRows, min(maxRows, x)))) // fits int: at most maxRows either way
	}
	rg := at.rg
	rows, columns := at.size()
	list := args[0].arr
	if list != nil {
		rows, columns, isRef = list.rows, list.columns, true
	}
	switch fn {
	case "ROWS", "COLUMNS":
		if len(args) != 1 || !isRef {
			return refused()
		}
		if fn == "ROWS" {
			return number(rows)
		}
		return number(columns)
	case "COUNTA":
		// An array of whole columns stands for more elements than a 32-bit
		// int counts.
		n := int64(0)
		for _, a := range args {
			switch {
			case a.multiple():
				p.eachOf(a, func(v fval, times int) bool {
					if p.e.holds(v) {
						n += int64(times)
					}
					return true
				})
			case p.e.holds(a):
				n++
			case a.row == 0:
				// Excel counts an argument that is not given.
				return refused()
			}
		}
		return numberValue(float64(n)), true
	case "CHOOSE":
		i := whole(0, 0)
		switch {
		case errV != nil:
			return fval{v: *errV}, true
		case i < 1 || i >= len(args):
			return failed(errValue)
		}
		return args[i], true
	case "OFFSET":
		if len(args) < 3 || len(args) > 5 || !isRef {
			return refused()
		}
		r, c, h, w := rg.FirstRow+whole(1, 0), rg.FirstColumn+whole(2, 0), whole(3, rows), whole(4, columns)
		if errV != nil {
			return fval{v: *errV}, true
		}
		// A negative height counts the rows up from the first, a negative
		// width the columns to its left.
		r0, r1, c0, c1 := r, r+h-1, c, c+w-1
		if h < 0 {
			r0, r1 = r+h+1, r
		}
		if w < 0 {
			c0, c1 = c+w+1, c
		}
		if h == 0 || w == 0 || r0 < 0 || c0 < 0 || r1 >= maxRows || c1 >= maxColumns {
			return failed(errRef)
		}
		return p.reference(at.sheet, r0, c0, r1, c1), true
	case "INDEX":
		if len(args) < 2 || len(args) > 3 || !isRef {
			return refused()
		}
		r, c := whole(1, 0), whole(2, 0)
		if len(args) == 2 && rows == 1 {
			// The one number counts along a row.
			r, c = 0, r
		}
		switch {
		case errV != nil:
			return fval{v: *errV}, true
		case r < 0 || c < 0:
			return failed(errValue)
		case r > rows || c > columns:
			return failed(errRef)
		}
		if list != nil {
			return p.part(list, r, c)
		}
		// 0 stands for every row, or every column.
		if r > 0 {
			rg.FirstRow, rg.LastRow = rg.FirstRow+r-1, rg.FirstRow+r-1
		}
		if c > 0 {
			rg.FirstColumn, rg.LastColumn = rg.FirstColumn+c-1, rg.FirstColumn+c-1
		}
		return p.reference(at.sheet, rg.FirstRow, rg.FirstColumn, rg.LastRow, rg.LastColumn), true
	}
	// INDIRECT: its one text, an A1 reference or a name.
	if len(args) > 2 || args[0].multiple() || args[0].v.Kind != Text {
		return refused()
	}
	if len(args) == 2 {
		if a1, err := p.e.condition(args[1].v); err != nil || a1 == 0 {
			// A reference in the R1C1 style.
			return refused()
		}
	}
	f := args[0].v.Text
	if !p.e.doc.ExcelRules && strings.ContainsAny(f, "!.") {
		// Calc reads the name of a sheet by a setting of its user.
		return refused()
	}
	if !p.e.charge(f, p.read) {
		return fval{}, false
	}
	q := &fparser{e: p.e, src: strings.TrimSpace(f), sheet: p.sheet, row: p.row, col: p.col, depth: p.depth, start: p.start, given: p.given, placing: p.placing, read: p.read}
	v, ok := q.joined()
	if !ok || q.pos != len(q.src) {
		return refused()
	}
	if _, ok := v.ref(); !ok {
		return failed(errRef)
	}
	return v, true
}

// part returns the element of a at the row r and the column c, from 1, 0 standing
// for every row, or every column.
func (p *fparser) part(a *array, r, c int) (fval, bool) {
	if a.rows == 1 {
		r = 1
	}
	if a.columns == 1 {
		c = 1
	}
	switch {
	case r > 0 && c > 0:
		return a.at(r-1, c-1), true
	case r == 0 && c == 0:
		return fval{arr: a}, true
	}
	rows, columns, held := a.rows, a.columns, a.held()
	if r > 0 {
		rows, held = 1, 1
	} else {
		columns = 1
	}
	out := p.e.newArray(rows, columns, held)
	if out == nil {
		return fval{}, false
	}
	for i := range out.values {
		row, column := i, c-1
		if r > 0 {
			row, column = r-1, i
		}
		if !p.e.live() || !p.e.put(out, i, a.value(row, column)) {
			return fval{}, false
		}
	}
	return fval{arr: out}, true
}

// holds reports whether the cell v was read from holds something: an empty
// string, which the arithmetic of Calc reads as an empty cell
// ([formulaEval.stored]), and a formula that reads an empty cell do.
func (e *formulaEval) holds(v fval) bool {
	if v.v.Kind != Empty {
		return true
	}
	if v.row == 0 || e.grid(v.sheet) == nil {
		return false
	}
	cell := e.grid(v.sheet).cell(v.row-1, v.col-1)
	return cell != nil && (cell.EmptyText || cell.Formula != "")
}

// numberOf returns the number the argument v gives, or the error it is.
func numberOf(v fval) (float64, *Value) { return number(scalar(v)) }
