package sheet

import (
	"math"
	"strings"
)

// referenceFunctions are the functions that take or give back references,
// and read cells by their place (ECMA-376 Part 1, 18.17.7), which
// [fparser.referenceFunction] computes by Excel's rules. Calc's differ in
// what a text matches and in the addresses INDIRECT reads: under them the
// cells keep their stored results.
var referenceFunctions = map[string]bool{
	"CHOOSE": true, "COLUMNS": true, "COUNTA": true, "INDEX": true,
	"INDIRECT": true, "MATCH": true, "OFFSET": true, "ROWS": true,
}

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
	at, isRef := args[0].ref()
	// whole returns the whole part of argument i, or other when it is not
	// given: at most the cells of a column either way.
	var errV *Value
	whole := func(i, other int) int {
		if i >= len(args) || args[i].rng == nil && args[i].v.Kind == Empty && args[i].row == 0 {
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
	rows, columns := rg.LastRow-rg.FirstRow+1, rg.LastColumn-rg.FirstColumn+1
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
		n := 0
		for _, a := range args {
			switch {
			case a.rng != nil:
				p.e.eachCell(a.rng, p.depth, func(v fval) bool {
					if v.v.Kind != Empty {
						n++
					}
					return true
				})
			case a.v.Kind != Empty:
				n++
			case a.row == 0:
				// Excel counts an argument that is not given.
				return refused()
			}
		}
		return number(n)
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
		// 0 stands for every row, or every column.
		if r > 0 {
			rg.FirstRow, rg.LastRow = rg.FirstRow+r-1, rg.FirstRow+r-1
		}
		if c > 0 {
			rg.FirstColumn, rg.LastColumn = rg.FirstColumn+c-1, rg.FirstColumn+c-1
		}
		return p.reference(at.sheet, rg.FirstRow, rg.FirstColumn, rg.LastRow, rg.LastColumn), true
	case "MATCH":
		if len(args) < 2 || len(args) > 3 || args[0].rng != nil {
			return refused()
		}
		in, ok := args[1].ref()
		if !ok {
			return refused()
		}
		kind := whole(2, 1)
		if errV != nil {
			return fval{v: *errV}, true
		}
		n, ok := p.match(args[0].v, in, kind)
		switch {
		case !ok:
			return refused()
		case n == 0:
			return failed("#N/A")
		}
		return number(n)
	}
	// INDIRECT: its one text, an A1 reference or a name.
	if len(args) > 2 || args[0].rng != nil || args[0].v.Kind != Text {
		return refused()
	}
	if len(args) == 2 {
		if a1, err := p.e.condition(args[1].v); err != nil || a1 == 0 {
			// A reference in the R1C1 style.
			return refused()
		}
	}
	f := args[0].v.Text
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

// numberOf returns the number the argument v gives, or the error it is.
func numberOf(v fval) (float64, *Value) { return number(scalar(v)) }

// match returns the place, counted from 1, of the value x in the cells of
// in, one row or column of them, 0 for none (ECMA-376 Part 1, 18.17.7,
// MATCH): the first equal one when kind is 0, else, in cells that rise when
// kind is positive and fall when it is negative, the last that is not past
// x. A cell of another type than x is passed over. It is false for a text
// with wildcards and for the empty value.
func (p *fparser) match(x Value, in frange, kind int) (int, bool) {
	if x.Kind == Empty || x.Kind == Text && kind == 0 && strings.ContainsAny(x.Text, "*?~") {
		return 0, false
	}
	if in.rg.FirstRow != in.rg.LastRow && in.rg.FirstColumn != in.rg.LastColumn || x.Kind == Error {
		return 0, true
	}
	past := map[bool]string{true: ">", false: "<"}[kind > 0]
	n := 0
	p.e.eachCell(&in, p.depth, func(v fval) bool {
		if v.v.Kind != x.Kind {
			return true
		}
		at := v.row - in.rg.FirstRow + v.col - 1 - in.rg.FirstColumn
		if kind == 0 {
			if c := p.e.compare("=", v.v, x); c.v.Number != 0 {
				n = at
				return false
			}
			return true
		}
		if c := p.e.compare(past, v.v, x); c.v.Number != 0 {
			return false
		}
		n = at
		return true
	})
	return n, true
}
