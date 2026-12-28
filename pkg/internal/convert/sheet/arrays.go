package sheet

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// maxArrayElements caps the elements an array holds, the rows past the last
// one in use counting once. Anti-DoS guard, not spec-mandated: two short
// ranges, one across and one down, make as many as their product. A formula
// past it is not computed.
const maxArrayElements = 1 << 20

// arrayValueCost is what an element of an array costs the conversion's budget:
// its [Value].
const arrayValueCost = 32

// maxKeptElements caps the elements of the arrays the ranges of one conversion
// keep together ([fparser.matrix]).
const maxKeptElements = 1 << 19

// array is a rectangle of values: those of a range, or what a formula computes
// of them, element by element.
type array struct {
	rows, columns int
	// values are those of the first rows, row by row. The last of these rows
	// stands for each row after it: past the last row a sheet uses all are
	// alike.
	values []Value
	// from is the range the values are those of, nil for computed ones.
	from *frange
	// charged is what the array holds of the budget ([formulaEval.drop]), 0
	// for one kept for the next formula, and room the part of it that waits
	// for texts ([formulaEval.put]).
	charged, room int64
}

// held returns how many rows a holds.
func (a *array) held() int { return len(a.values) / a.columns }

// value returns the element at the row r and the column c, which a has.
func (a *array) value(r, c int) Value {
	return a.values[min(r, a.held()-1)*a.columns+c]
}

// at is value for a formula, which reads the place of a cell of a range. The
// one row, or the one column, of an array stands for each of the others.
func (a *array) at(r, c int) fval {
	if a.rows == 1 {
		r = 0
	}
	if a.columns == 1 {
		c = 0
	}
	v := fval{v: a.value(r, c)}
	if a.from != nil {
		v.row, v.col, v.sheet = a.from.rg.FirstRow+r+1, a.from.rg.FirstColumn+c+1, a.from.sheet
	}
	return v
}

// each calls fn with each element of the rows a holds, row by row, and the
// number of rows it stands for, until fn returns false.
func (a *array) each(e *formulaEval, fn func(v fval, times int) bool) {
	for r, held := 0, a.held(); r < held; r++ {
		times := 1
		if r == held-1 {
			times = a.rows - r
		}
		for c := range a.columns {
			if !e.live() || !fn(a.at(r, c), times) {
				return
			}
		}
	}
}

// hold charges n bytes more for the formula being evaluated, before they are
// taken, and reports whether the budget has them. [formulaEval.give] gives them
// back, or the end of the formula ([formulaEval.dropSince]). The values that wait
// for the next arrays make room first.
func (e *formulaEval) hold(n int64) bool {
	mem := e.mem
	if len(e.spares) > 0 && mem.Held()+n > mem.Limits().MaxConvertMemoryBytes {
		e.dropSpares()
	}
	if !mem.Take(n, 1, "formula arrays") {
		if e.err == nil {
			e.err = context.Cause(e.ctx)
		}
		return false
	}
	e.arrayBytes += n
	return true
}

// give gives back n bytes of those [formulaEval.hold] charged.
func (e *formulaEval) give(n int64) {
	e.arrayBytes -= n
	e.mem.Release(n)
}

// textGrain is how many bytes of texts an array charges at once: a charge for
// each of its texts would take longer than the text.
const textGrain = 1 << 12

// put sets the element i of a to v, whose text it charges first, and reports
// whether the evaluation goes on.
func (e *formulaEval) put(a *array, i int, v Value) bool {
	if n := int64(len(v.Text)); n > a.room {
		more := max(n, textGrain)
		if !e.hold(more) {
			return false
		}
		a.charged, a.room = a.charged+more, a.room+more
	}
	a.room -= int64(len(v.Text))
	a.values[i] = v
	return true
}

// maxSpares is how many arrays no value reads any more a conversion keeps for the
// next ones: as many as an operator reads.
const maxSpares = 2

// newArray returns an array of the given shape that holds the first rows held,
// nil when it holds more than [maxArrayElements] or passes the budget.
func (e *formulaEval) newArray(rows, columns, held int) *array {
	if columns > maxArrayElements/held {
		if e.why == "" {
			e.why = fmt.Sprintf("it computes an array of more than %d elements", maxArrayElements)
		}
		return nil
	}
	n := int64(held) * int64(columns)
	for i, values := range e.spares {
		// A small array leaves a large one to the next.
		if room := int64(cap(values)); room >= n && room <= 4*n+1024 {
			e.spares = slices.Delete(e.spares, i, i+1)
			a := &array{rows: rows, columns: columns, values: values[:n], charged: int64(cap(values)) * arrayValueCost}
			e.arrayBytes += a.charged
			return a
		}
	}
	// The memory is cleared, which takes time a long array of few cells counts.
	if e.worked(int(n)); !e.hold(n * arrayValueCost) { // fits int: at most maxArrayElements
		return nil
	}
	return &array{rows: rows, columns: columns, values: make([]Value, n), charged: n * arrayValueCost}
}

// drop takes the memory of the array of v for the next arrays, or gives back what
// it holds of the budget, unless the array is that of kept: no value reads it
// again. Its texts are given back at once.
func (e *formulaEval) drop(v, kept fval) {
	if v.arr == nil || v.arr == kept.arr || v.arr.charged == 0 {
		return
	}
	values := int64(cap(v.arr.values)) * arrayValueCost
	e.give(v.arr.charged - values)
	e.arrayBytes -= values
	clear(v.arr.values)
	if len(e.spares) == maxSpares {
		// The largest serve the most.
		if at := slices.IndexFunc(e.spares, func(s []Value) bool { return cap(s) < cap(v.arr.values) }); at >= 0 {
			v.arr.values, e.spares[at] = e.spares[at], v.arr.values
		}
		e.mem.Release(int64(cap(v.arr.values)) * arrayValueCost)
	} else {
		e.spares = append(e.spares, v.arr.values)
	}
	v.arr.values, v.arr.charged, v.arr.room = nil, 0, 0
}

// dropSpares gives back what the memory that waits for the next arrays holds of
// the budget.
func (e *formulaEval) dropSpares() {
	for _, s := range e.spares {
		e.mem.Release(int64(cap(s)) * arrayValueCost)
	}
	e.spares = nil
}

// release gives back what the arrays kept for the formulas hold of the budget,
// once they are computed.
func (e *formulaEval) release() {
	e.dropSpares()
	e.mem.Release(int64(e.keptElements) * arrayValueCost)
	e.rangeArrays, e.keptElements = nil, 0
}

// dropSince gives back what the arrays charged since held was the count
// ([formulaEval.arrayBytes]) hold.
func (e *formulaEval) dropSince(held int64) {
	e.mem.Release(e.arrayBytes - held)
	e.arrayBytes, e.sortedOf, e.sortedArray = held, nil, numberList{}
}

// several reports whether v is an array, or a range to read as one.
func (p *fparser) several(v fval) bool {
	return v.arr != nil || v.rng != nil && p.lifts
}

// matrix returns v as an array: the values of a range, the elements of an array,
// or the one element of a value. It is nil when the evaluation stopped, and for
// more than [maxArrayElements]. An array of a range that is read again is kept
// for the formulas after.
func (p *fparser) matrix(v fval) *array {
	switch {
	case v.arr != nil:
		return v.arr
	case v.rng == nil:
		return &array{rows: 1, columns: 1, values: []Value{v.v}, from: placeOfOne(v)}
	}
	e := p.e
	kept, met := e.rangeArrays[*v.rng]
	if kept != nil {
		return kept
	}
	rows, columns := v.rng.size()
	used := 0
	if s := v.rng.sheet; s >= 0 && s < len(e.grids) && e.grids[s] != nil {
		if order := e.grids[s].rowOrder; len(order) > 0 {
			used = max(0, min(order[len(order)-1]-v.rng.rg.FirstRow+1, rows))
		}
	}
	a := e.newArray(rows, columns, min(used+1, rows))
	if a == nil {
		return nil
	}
	a.from = v.rng
	bound := e.bound
	e.eachCell(v.rng, p.depth, func(cell fval) bool {
		if cell.row > 0 {
			a.values[(cell.row-1-v.rng.rg.FirstRow)*columns+cell.col-1-v.rng.rg.FirstColumn] = cell.v
		}
		return true
	})
	if e.deep != nil || e.err != nil {
		return nil
	}
	if e.rangeArrays == nil {
		e.rangeArrays = map[frange]*array{}
	}
	switch {
	case !met && len(e.rangeArrays) < maxKeptElements/keptSteps:
		e.rangeArrays[*v.rng] = nil
	case met && e.bound == bound && e.keptElements+cap(a.values) <= maxKeptElements:
		// It stays charged until [formulaEval.release].
		e.keptElements += cap(a.values)
		e.arrayBytes -= a.charged
		a.charged = 0
		e.rangeArrays[*v.rng] = a
	}
	return a
}

// placeOfOne returns the one cell v is a reference to, nil for another value.
func placeOfOne(v fval) *frange {
	if at, ok := v.ref(); ok {
		return &at
	}
	return nil
}

// lift calls of with each element of args, those that lifted names read element
// by element and the others whole, and returns the array of the results. An
// argument of one row, or of one column, gives it to each of the others. It is
// false for shapes that do not go together, whose results the applications do
// not agree on.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/forum-mso-en4-134670.xlsx, saved by Excel, holds the
//     results of 147 array formulas over comparisons and IF, and
//     libreoffice/ods: sc/tdf127982.ods those of 10.
func (p *fparser) lift(args []fval, lifted func(i int) bool, of func(args []fval) (fval, bool)) (fval, bool) {
	rows, columns, held := 1, 1, 1
	matrices := make([]*array, len(args))
	for i, arg := range args {
		if !lifted(i) || !p.several(arg) {
			continue
		}
		m := p.matrix(arg)
		if m == nil || m.rows > 1 && rows > 1 && m.rows != rows || m.columns > 1 && columns > 1 && m.columns != columns {
			return fval{}, false
		}
		matrices[i] = m
		rows, columns = max(rows, m.rows), max(columns, m.columns)
		held = max(held, m.held())
	}
	out := p.e.newArray(rows, columns, held)
	if out == nil {
		return fval{}, false
	}
	p.e.reads += len(out.values)
	one := append([]fval(nil), args...)
	for r := range held {
		for c := range columns {
			if !p.e.live() {
				return fval{}, false
			}
			for i, m := range matrices {
				if m != nil {
					one[i] = m.at(r, c)
				}
			}
			v, ok := of(one)
			if !ok || v.multiple() || p.e.deep != nil {
				return fval{}, false
			}
			if v.v.Kind == Empty {
				if !p.e.doc.ExcelRules {
					// Calc keeps an element that holds nothing.
					return fval{}, false
				}
				v.v = Value{Kind: Number}
			}
			if !p.e.put(out, r*columns+c, v.v) {
				return fval{}, false
			}
		}
	}
	result := fval{arr: out}
	for _, m := range matrices {
		if m != nil {
			p.e.drop(fval{arr: m}, result)
		}
	}
	return result, true
}

// binary calls of with a and b, one value each or, where one is an array, of
// each pair of their elements; false where a range stands for all its cells.
func (p *fparser) binary(a, b fval, of func(a, b fval) fval) (fval, bool) {
	if !p.several(a) && !p.one(&a) || !p.several(b) && !p.one(&b) {
		return fval{}, false
	}
	if !p.several(a) && !p.several(b) {
		return of(a, b), true
	}
	return p.lift([]fval{a, b}, func(int) bool { return true }, func(args []fval) (fval, bool) { return of(args[0], args[1]), true })
}

// constant reads an array constant, its brace read: "{1,2;3,4}" of Excel, whose
// semicolon ends a row, and "{1;2|3;4}" of OpenFormula, whose bar does (ECMA-376
// Part 1, 18.17.2.7; ODF 1.3 Part 4, 5.13).
func (p *fparser) constant() (fval, bool) {
	next, end := ",", ";"
	if !p.e.doc.ExcelRules {
		next, end = ";", "|"
	}
	out := &array{rows: 1}
	for {
		sign := 1.0
		if p.eat("-") {
			sign = -1
		} else {
			p.eat("+")
		}
		if p.space(); p.pos >= len(p.src) {
			return fval{}, false
		}
		var v fval
		var ok bool
		switch c := p.src[p.pos]; {
		case c == '"':
			v, ok = p.str()
		case c == '#':
			v, ok = p.errorCode()
		case c >= '0' && c <= '9' || c == '.':
			v, ok = p.number()
			v.v.Number *= sign
		default:
			switch word := p.word(); {
			case strings.EqualFold(word, "TRUE"):
				v, ok = boolValue(true), true
			case strings.EqualFold(word, "FALSE"):
				v, ok = boolValue(false), true
			}
		}
		if !ok {
			return fval{}, false
		}
		if n := len(out.values); n == cap(out.values) {
			// The array holds the new list and the old one while it is copied.
			room, before := max(16, 2*n), out.charged
			if !p.e.hold(int64(room) * arrayValueCost) {
				return fval{}, false
			}
			out.values = append(make([]Value, 0, room), out.values...)
			out.charged = int64(room) * arrayValueCost
			p.e.give(before)
		}
		if out.values = append(out.values, v.v); !p.e.live() {
			return fval{}, false
		}
		switch {
		case p.eat(next):
			continue
		case p.eat(end):
			if out.columns == 0 {
				out.columns = len(out.values)
			}
			if len(out.values) != out.rows*out.columns { // fits int: the rows before are full, so at most twice the values held
				return fval{}, false
			}
			out.rows++
			continue
		case !p.eat("}"):
			return fval{}, false
		}
		if out.columns == 0 {
			out.columns = len(out.values)
		}
		return fval{arr: out}, len(out.values) == out.rows*out.columns // fits int: the rows before are full, so at most twice the values held
	}
}

// numbered returns the numbers of the rows of at, or of its columns, as ROW and
// COLUMN give them where a range is an array.
func (p *fparser) numbered(at frange, down bool) (fval, bool) {
	n, columns := at.size()
	first := at.rg.FirstRow
	var a *array
	if down {
		a = p.e.newArray(n, 1, n)
	} else {
		n, first = columns, at.rg.FirstColumn
		a = p.e.newArray(1, n, 1)
	}
	if a == nil {
		return fval{}, false
	}
	for i := range a.values {
		if !p.e.live() {
			return fval{}, false
		}
		a.values[i] = Value{Kind: Number, Number: float64(first + i + 1)}
	}
	return fval{arr: a}, true
}

// sumProduct computes SUMPRODUCT of args: the sum of the products of the
// elements of its arrays, each a range or a computation over ranges (ECMA-376
// Part 1, 18.17.7, SUMPRODUCT; ODF 1.3 Part 4, SUMPRODUCT). An element that is
// no number counts as 0, and so does TRUE under Excel's rules, where a text
// alone, no array, is an error.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf134234.ods divides
//     SUMPRODUCT(--(C=A1);--(B="B");E;D), 9,890 rows each, by a sum of 3:
//     LibreOffice prints $36.5400.
//   - probe, xlsx: LibreOffice 26.8.3.1 computes 3 for
//     SUMPRODUCT(--(A1:A15="apple"),B1:B15), text and empty cells among B1:B15
//     and #VALUE! for SUMPRODUCT(B1:B3,B1:B2).
//   - probe, ods: LibreOffice 26.8.3.1 computes 10 for SUMPRODUCT(ROW(A1:A4)).
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx, saved by Excel,
//     holds #VALUE! for SUMPRODUCT(G1330:G1330,I1330:I1330), a text and 2.
func (p *fparser) sumProduct(args []fval) (fval, bool) {
	if len(args) == 0 {
		return fval{}, false
	}
	excel := p.e.doc.ExcelRules
	matrices, held := make([]*array, len(args)), 1
	for i, arg := range args {
		m := p.matrix(arg)
		if m == nil {
			return fval{}, false
		}
		if m.rows != 1 || m.columns != 1 {
			held = max(held, m.held())
		}
		matrices[i] = m
	}
	rows, columns := matrices[0].rows, matrices[0].columns
	for _, m := range matrices {
		if m.rows != rows || m.columns != columns {
			return errorValue(errValue), true
		}
	}
	total := 0.0
	for r := range held {
		times := 1.0
		if r == held-1 {
			times = float64(rows - r)
		}
		for c := range columns {
			if !p.e.live() {
				return fval{}, false
			}
			product := 1.0
			for _, m := range matrices {
				switch v := m.value(r, c); {
				case v.Kind == Error:
					return fval{v: v}, true
				case v.Kind == Number, v.Kind == Bool && !excel:
					product = float64(product * v.Number)
				case v.Kind == Text && excel && rows == 1 && columns == 1:
					return errorValue(errValue), true
				default:
					product = 0
				}
			}
			total += float64(product * times)
		}
	}
	if !numeric.Finite(total) {
		return errorValue(errNum), true
	}
	return numberValue(total), true
}
