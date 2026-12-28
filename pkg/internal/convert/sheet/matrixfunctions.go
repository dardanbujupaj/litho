package sheet

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// pairFunctions are the functions of the numbers two arrays have at the same
// places (ECMA-376 Part 1, 18.17.7; ODF 1.3 Part 4, 6.16 and 6.18).
var pairFunctions = map[string]bool{
	"SUMX2MY2": true, "SUMX2PY2": true, "SUMXMY2": true,
	"CORREL": true, "PEARSON": true, "RSQ": true, "SLOPE": true, "INTERCEPT": true, "STEYX": true,
	"COVAR": true, "COVARIANCE.P": true, "COVARIANCE.S": true, "FORECAST": true, "FORECAST.LINEAR": true,
}

// pairs adds to xs and ys the numbers of the arrays x and y, a place where one of
// them has none left out, and returns the error the function gives; false for
// arrays it does not read.
func (p *fparser) pairs(x, y fval, xs, ys *numberList) (failed *Value, ok bool) {
	a, b := p.matrix(x), p.matrix(y)
	if a == nil || b == nil {
		return nil, false
	}
	if a.rows != b.rows || a.columns != b.columns {
		// Two of as many elements in another shape go together in a way the
		// applications do not agree on.
		text := errNA
		if !p.e.doc.ExcelRules {
			text = errValue
		}
		return &Value{Kind: Error, Text: text}, int64(a.rows)*int64(a.columns) != int64(b.rows)*int64(b.columns)
	}
	held := max(a.held(), b.held())
	for r := range held {
		for c := range a.columns {
			if !p.e.live() {
				return nil, false
			}
			v, w := a.value(r, c), b.value(r, c)
			switch {
			case v.Kind == Error:
				return &v, true
			case w.Kind == Error:
				return &w, true
			case v.Kind != Number || w.Kind != Number:
				continue
			case r == held-1 && held < a.rows:
				// The numbers of the rows after are not counted here.
				return nil, false
			}
			if !p.e.add(xs, v.Number, 1) || !p.e.add(ys, w.Number, 1) {
				return nil, false
			}
		}
	}
	return nil, true
}

// pairFunction computes the function fn of [pairFunctions] of args; false for
// arguments it does not read.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx, saved by Excel, holds
//     the results of SUMX2MY2, SUMX2PY2 and SUMXMY2 over ranges of numbers and
//     texts, and #N/A for two of different lengths.
//   - probe, xlsx: LibreOffice 26.8.3.1 computes the same results for each of the
//     others.
func (p *fparser) pairFunction(fn string, args []fval) (fval, bool) {
	at := 0.0
	if fn == "FORECAST" || fn == "FORECAST.LINEAR" {
		if len(args) != 3 {
			return fval{}, false
		}
		a := &arguments{e: p.e, list: args}
		if at = a.number(0, 0); a.refused || a.failed != nil {
			return a.outcome()
		}
		args = args[1:]
	}
	if len(args) != 2 {
		return fval{}, false
	}
	// The regressions name the dependent values first.
	var dependent, other numberList
	defer p.e.free(&dependent)
	defer p.e.free(&other)
	failed, ok := p.pairs(args[0], args[1], &dependent, &other)
	ys, xs := dependent.nums, other.nums
	switch {
	case !ok:
		return fval{}, false
	case failed != nil:
		return fval{v: *failed}, true
	}
	n := float64(len(xs))
	switch fn {
	case "SUMX2MY2", "SUMX2PY2", "SUMXMY2":
		if n == 0 {
			return fval{}, false
		}
		sum := 0.0
		for i, x := range ys {
			y := xs[i]
			switch fn {
			case "SUMX2MY2":
				sum += float64(x*x) - float64(y*y)
			case "SUMX2PY2":
				sum += float64(x*x) + float64(y*y)
			default:
				sum += float64((x - y) * (x - y))
			}
		}
		return numberValue(sum), true
	}
	if n == 0 {
		return errorValue(errDiv0), true
	}
	meanX, meanY := 0.0, 0.0
	for i := range xs {
		meanX += xs[i]
		meanY += ys[i]
	}
	meanX, meanY = meanX/n, meanY/n
	// The mean of equal numbers may round to another: they have no variance.
	if alike(xs) {
		meanX = xs[0]
	}
	if alike(ys) {
		meanY = ys[0]
	}
	var xx, yy, xy float64
	for i := range xs {
		x, y := xs[i]-meanX, ys[i]-meanY
		xx += float64(x * x)
		yy += float64(y * y)
		xy += float64(x * y)
	}
	var out, of float64
	switch fn {
	case "COVAR", "COVARIANCE.P":
		out, of = xy, n
	case "COVARIANCE.S":
		out, of = xy, n-1
	case "CORREL", "PEARSON":
		out, of = xy, float64(math.Sqrt(xx)*math.Sqrt(yy))
	case "RSQ":
		out, of = float64(xy*xy), float64(xx*yy)
	case "SLOPE":
		out, of = xy, xx
	case "STEYX":
		if n < 3 || xx == 0 {
			return errorValue(errDiv0), true
		}
		return numberValue(math.Sqrt(max(0, yy-float64(xy*xy)/xx) / (n - 2))), true
	default:
		if xx == 0 {
			return errorValue(errDiv0), true
		}
		return numberValue(meanY + float64(xy/xx*(at-meanX))), true
	}
	if of == 0 || !numeric.Finite(of) {
		return errorValue(errDiv0), true
	}
	return numberValue(out / of), true
}

// alike reports whether every number of nums is the first.
func alike(nums []float64) bool {
	return !slices.ContainsFunc(nums, func(n float64) bool { return n != nums[0] })
}

// product computes MMULT: the matrix product of two arrays of numbers.
func (p *fparser) product(args []fval) (fval, bool) {
	if len(args) != 2 {
		return fval{}, false
	}
	a, b := p.matrix(args[0]), p.matrix(args[1])
	if a == nil || b == nil {
		return fval{}, false
	}
	for _, m := range []*array{a, b} {
		p.e.passed(len(m.values))
		for _, v := range m.values {
			if v.Kind == Error {
				return fval{v: v}, true
			}
			if v.Kind != Number {
				return errorValue(errValue), true
			}
		}
	}
	if a.columns != b.rows {
		return errorValue(errValue), true
	}
	// The products grow faster than the cells: past those a conversion reads
	// the formula is not computed.
	products := int64(a.held()) * int64(a.columns) * int64(b.columns)
	if products > maxFormulaCells {
		if p.e.why == "" {
			p.e.why = fmt.Sprintf("it adds more than %d products", maxFormulaCells)
		}
		return fval{}, false
	}
	p.e.reads += int(products) // fits int: at most maxFormulaCells
	out := p.e.newArray(a.rows, b.columns, a.held())
	if out == nil {
		return fval{}, false
	}
	for r := range out.held() {
		for c := range b.columns {
			sum := 0.0
			for i := range a.columns {
				if !p.e.live() {
					return fval{}, false
				}
				sum += float64(a.value(r, i).Number * b.value(i, c).Number)
			}
			if out.values[r*b.columns+c] = numberValue(sum).v; !numeric.Finite(sum) {
				return errorValue(errNum), true
			}
		}
	}
	return fval{arr: out}, true
}

// transposed computes TRANSPOSE: the rows of an array as columns.
func (p *fparser) transposed(args []fval) (fval, bool) {
	if len(args) != 1 {
		return fval{}, false
	}
	a := p.matrix(args[0])
	if a == nil {
		return fval{}, false
	}
	out := p.e.newArray(a.columns, a.rows, a.columns)
	if out == nil {
		return fval{}, false
	}
	for r := range a.rows {
		for c := range a.columns {
			v := a.value(r, c)
			if v.Kind == Empty {
				v = Value{Kind: Number}
			}
			if !p.e.live() || !p.e.put(out, c*a.rows+r, v) {
				return fval{}, false
			}
		}
	}
	return fval{arr: out}, true
}

// frequency computes FREQUENCY: how many numbers of the first argument are at
// most each number of the second and past the one before it, then how many are
// past them all. A number of the second that comes again counts none.
func (p *fparser) frequency(args []fval) (fval, bool) {
	if len(args) != 2 {
		return fval{}, false
	}
	l := p.numbers(args[:1], numbersOf{})
	defer p.e.free(&l)
	if l.failed != nil {
		return fval{v: *l.failed}, true
	}
	ends := p.numbers(args[1:], numbersOf{each: true})
	defer p.e.free(&ends)
	if ends.failed != nil {
		return fval{v: *ends.failed}, true
	}
	bounds := ends.nums
	out := p.e.newArray(len(bounds)+1, 1, len(bounds)+1)
	// The order of the bounds takes 8 bytes for each.
	size := int64(len(bounds)) * 8
	if out == nil || !p.e.hold(size) {
		return fval{}, false
	}
	defer p.e.give(size)
	order := make([]int, len(bounds))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return cmp.Compare(bounds[i], bounds[j]) })
	for i := range out.values {
		out.values[i].Kind = Number
	}
	for i, n := range l.nums {
		if !p.e.live() {
			return fval{}, false
		}
		at := sort.Search(len(order), func(i int) bool { return bounds[order[i]] >= n })
		if at < len(order) {
			at = order[at]
		}
		out.values[at].Number += l.weight(i)
	}
	return fval{arr: out}, true
}
