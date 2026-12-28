package sheet

import "fmt"

// maxArrayElements caps the elements of the arrays one SUMPRODUCT multiplies,
// the rows past the last one in use counting once. Anti-DoS guard, not
// spec-mandated: each element reads the arguments again, and two short ranges,
// one across and one down, make as many as their product.
const maxArrayElements = 1 << 20

// arrayElement is the element of its arrays an argument is read for
// ([fparser.sumProduct]).
type arrayElement struct {
	row, column int
	// rows and columns are the shape of the argument, the largest of its
	// ranges, and used the rows of them that hold something.
	rows, columns, used int
	// uneven marks an argument whose ranges have shapes that do not go
	// together.
	uneven bool
}

// of returns the value v has at the element: the cell of a range, whose one
// row, or one column, stands for each of the others.
func (el *arrayElement) of(p *fparser, v fval) fval {
	if v.rng == nil {
		return v
	}
	rows, columns := v.rng.size()
	fit := func(have *int, n int) {
		if n > 1 && *have > 1 && n != *have {
			el.uneven = true
		}
		*have = max(*have, n)
	}
	fit(&el.rows, rows)
	fit(&el.columns, columns)
	r, c := el.row, el.column
	if rows == 1 {
		r = 0
	} else if s := v.rng.sheet; s >= 0 && s < len(p.e.grids) && p.e.grids[s] != nil {
		if order := p.e.grids[s].rowOrder; len(order) > 0 {
			el.used = max(el.used, min(order[len(order)-1]-v.rng.rg.FirstRow+1, rows))
		}
	}
	if columns == 1 {
		c = 0
	}
	if r >= rows || c >= columns {
		return fval{}
	}
	at := p.e.cellIn(v.rng, r, c, p.depth)
	at.row, at.col, at.sheet = v.rng.rg.FirstRow+r+1, v.rng.rg.FirstColumn+c+1, v.rng.sheet
	return at
}

// elementwise reports whether the function fn, inside the arguments of
// SUMPRODUCT, reads its argument i element by element. The others read their
// ranges whole, as SUM does.
func (e *formulaEval) elementwise(fn string, i int) bool {
	if first, ok := conditionalFunctions[fn]; ok {
		return i > first && (i-first)%2 == 1
	}
	switch fn {
	case "ABS", "INT", "ISEVEN", "ISODD", "MOD", "ROUND", "HOUR", "MINUTE", "SECOND", "DAY", "MONTH", "YEAR", "WEEKDAY", "NOT", "ROW", "COLUMN":
		return true
	case "ISREF", "N", "T", "XOR":
		return false
	}
	return e.function(fn).compute != nil
}

// sumProduct reads the arguments of SUMPRODUCT, its name read, and computes
// it: the sum of the products of the elements of its arrays, each a range or a
// computation over ranges (ECMA-376 Part 1, 18.17.7, SUMPRODUCT; ODF 1.3 Part
// 4, SUMPRODUCT). An element that is no number counts as 0, and so does TRUE
// under Excel's rules, where a text alone, no array, is an error. It keeps no
// array: the arguments are read again for each element.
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
func (p *fparser) sumProduct() (fval, bool) {
	start, outer, meets, arrays := p.pos, p.array, p.meets, p.arrays
	el := &arrayElement{}
	p.array, p.meets, p.arrays = el, false, true
	defer func() { p.array, p.meets, p.arrays = outer, meets, arrays }()
	var rows, columns int
	even := true
	// at computes the product of the elements at row and column.
	at := func(row, column int) (Value, bool) {
		if !p.e.live() {
			return Value{}, false
		}
		p.pos, el.row, el.column = start, row, column
		product := Value{Kind: Number, Number: 1}
		for i := 0; ; i++ {
			el.rows, el.columns = 1, 1
			v, ok := p.comparison()
			if !ok || el.uneven || p.e.deep != nil {
				return Value{}, false
			}
			if i == 0 {
				rows, columns = el.rows, el.columns
			} else if el.rows != rows || el.columns != columns {
				even = false
			}
			switch n := v.v; {
			case product.Kind == Error:
			case n.Kind == Error:
				product = n
			case n.Kind == Number, n.Kind == Bool && !p.e.doc.ExcelRules:
				product.Number *= n.Number
			case n.Kind == Text && p.e.doc.ExcelRules && el.rows == 1 && el.columns == 1:
				product = Value{Kind: Error, Text: errValue}
			default:
				product.Number = 0
			}
			if p.eat(")") {
				return product, true
			}
			if !p.eat(",") && !p.eat(";") {
				return Value{}, false
			}
		}
	}
	if _, ok := at(0, 0); !ok {
		return fval{}, false
	}
	if !even {
		return fval{v: Value{Kind: Error, Text: errValue}}, true
	}
	// The rows past the last in use are alike: one stands for them.
	used := min(el.used, rows)
	if columns > maxArrayElements/(used+1) {
		p.e.why = fmt.Sprintf("its SUMPRODUCT reads more than %d elements", maxArrayElements)
		return fval{}, false
	}
	total := 0.0
	for r := range min(used+1, rows) {
		times := 1.0
		if r == used {
			times = float64(rows - used)
		}
		for c := range columns {
			v, ok := at(r, c)
			if !ok {
				return fval{}, false
			}
			if v.Kind == Error {
				return fval{v: v}, true
			}
			total += float64(v.Number * times)
		}
	}
	return fval{v: Value{Kind: Number, Number: total}}, true
}
