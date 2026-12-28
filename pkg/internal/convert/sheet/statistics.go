package sheet

import (
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// numbersOf says which cells [fparser.numbers] passes over.
type numbersOf struct {
	// errors passes over the errors, which are the result otherwise.
	errors bool
	// skip, when not nil, reports a cell of a range to pass over.
	skip func(v fval) bool
}

// numbers returns the numbers of args, those of a range in its order, the
// format of the first, and the first error, nil for none: a range counts its
// numbers alone, and an argument that is a text the number it types, passed over
// when it is a reference to one cell.
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.3.1 computes 2 for PRODUCT, SUM and MEDIAN of
//     references to a cell of text and one of 2, and #VALUE! for SUM("nan";4).
func (p *fparser) numbers(args []fval, of numbersOf) (nums []float64, format string, failed *Value) {
	add := func(v fval) {
		if nums = append(nums, v.v.Number); format == "" {
			format = v.format
		}
	}
	for _, a := range args {
		if a.rng != nil {
			p.e.eachCell(a.rng, p.depth, func(v fval) bool {
				if of.skip != nil && of.skip(v) || p.e.whole && v.v.Kind == Bool {
					// Excel passes over the logical values of a reference
					// (ECMA-376 Part 1, 18.17.7, SUM).
					return true
				}
				switch v.v.Kind {
				case Number, Bool:
					add(v)
				case Error:
					if !of.errors {
						e := v.v
						failed = &e
						return false
					}
				case Empty:
					if p.e.zero(v) {
						add(v)
					}
				case Text:
				}
				return true
			})
			if failed != nil {
				return nil, "", failed
			}
			continue
		}
		v := a.v
		if of.skip != nil && of.skip(a) || a.row > 0 && (v.Kind == Text || p.e.whole && v.Kind == Bool) {
			// So it does the logical value of a reference to one cell, and
			// both applications its text.
			continue
		}
		switch v.Kind {
		case Number, Bool:
			add(a)
		case Error:
			if !of.errors {
				return nil, "", &v
			}
		case Text:
			if of.errors {
				continue
			}
			n, ok := typedNumber(v.Text)
			if !ok {
				return nil, "", &Value{Kind: Error, Text: errValue}
			}
			nums = append(nums, n)
		case Empty:
			if p.e.zero(a) {
				add(a)
			}
		}
	}
	return nums, format, nil
}

// aggregateNames names each aggregate by the name of [formulaEval.aggregate]:
// Excel 2010 names some again (ECMA-376 Part 1, 18.17.7).
var aggregateNames = map[string]string{
	"SUM": "SUM", "AVERAGE": "AVERAGE", "MIN": "MIN", "MAX": "MAX", "COUNT": "COUNT", "PRODUCT": "PRODUCT", "SUMSQ": "SUMSQ", "MEDIAN": "MEDIAN",
	"MODE": "MODE", "MODE.SNGL": "MODE", "STDEV": "STDEV", "STDEV.S": "STDEV", "STDEVP": "STDEVP", "STDEV.P": "STDEVP",
	"VAR": "VAR", "VAR.S": "VAR", "VARP": "VARP", "VAR.P": "VARP",
}

// aggregate computes the function fn of nums, format being that of the first.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes 2.16024689946929 for STDEV of
//     1.5 to 7.5 by 1, 2 for its STDEVP and 4.5 for its MEDIAN, and 2 for
//     MODE(1,2,2,3,3).
func (e *formulaEval) aggregate(fn string, nums []float64, format string) fval {
	out := 0.0
	switch fn {
	case "SUM":
		out = e.sum(nums)
	case "COUNT":
		out, format = float64(len(nums)), ""
	case "MIN", "MAX":
		for i, n := range nums {
			if i == 0 || (fn == "MIN") == (n < out) {
				out = n
			}
		}
	case "PRODUCT":
		if len(nums) > 0 {
			out = 1
		}
		for _, n := range nums {
			out = float64(out * n)
		}
	case "SUMSQ":
		for _, n := range nums {
			out += float64(n * n)
		}
	case "AVERAGE":
		if len(nums) == 0 {
			return errorValue(errDiv0)
		}
		out = e.sum(nums) / float64(len(nums))
	case "MEDIAN":
		if len(nums) == 0 {
			return errorValue(errNum)
		}
		slices.Sort(nums)
		out = quantile(nums, 0.5)
	case "MODE":
		most, counts := 1, map[float64]int{}
		for _, n := range nums {
			counts[n]++
			most = max(most, counts[n])
		}
		i := slices.IndexFunc(nums, func(n float64) bool { return counts[n] == most })
		if most == 1 {
			if e.doc.ExcelRules {
				return errorValue(errNA)
			}
			return errorValue(errValue)
		}
		out = nums[i]
	default:
		of := float64(len(nums))
		if !strings.HasSuffix(fn, "P") {
			of--
		}
		if of < 1 {
			return errorValue(errDiv0)
		}
		mean := 0.0
		for _, n := range nums {
			mean += n / float64(len(nums))
		}
		for _, n := range nums {
			out += float64((n - mean) * (n - mean))
		}
		if out /= of; strings.HasPrefix(fn, "STDEV") {
			out = math.Sqrt(out)
		}
	}
	if !numeric.Finite(out) {
		return errorValue(errNum)
	}
	return fval{v: Value{Kind: Number, Number: out}, format: format}
}

// quantile returns the value that the part at of the sorted nums, from 0 to 1,
// lies under, between two of them where it falls so.
func quantile(nums []float64, at float64) float64 {
	place := float64(at * float64(len(nums)-1))
	i := int(min(max(math.Floor(place), 0), float64(len(nums)-1))) // fits int: an index
	if i == len(nums)-1 {
		return nums[i]
	}
	return nums[i] + float64((place-float64(i))*(nums[i+1]-nums[i]))
}

// sortedNumbers are the numbers of a range in order, and the format of its
// first or the error it holds, kept so that a column of RANK or LARGE over one
// range sorts it once.
type sortedNumbers struct {
	nums   []float64
	format string
	failed *Value
}

// sorted returns the numbers of v in order, as [fparser.numbers] gives them:
// the caller changes none.
func (p *fparser) sorted(v fval) (nums []float64, format string, failed *Value) {
	if v.rng != nil {
		if s := p.e.sortedRanges[*v.rng]; s != nil {
			return s.nums, s.format, s.failed
		}
	}
	bound := p.e.bound
	nums, format, failed = p.numbers([]fval{v}, numbersOf{})
	slices.Sort(nums)
	if v.rng == nil || p.e.bound != bound || p.e.deep != nil || p.e.err != nil ||
		!limits.BudgetFrom(p.e.ctx).Take(int64(cap(nums))+sharedValueCost/8, 8, "formula results") {
		return nums, format, failed
	}
	if p.e.sortedRanges == nil {
		p.e.sortedRanges = map[frange]*sortedNumbers{}
	}
	p.e.sortedRanges[*v.rng] = &sortedNumbers{nums, format, failed}
	return nums, format, failed
}

// rangeFunction computes the functions that read ranges whole besides the
// aggregates and the lookups; false for arguments it does not read. known is
// false for the name of another function.
func (p *fparser) rangeFunction(fn string, args []fval) (v fval, known, ok bool) {
	switch fn {
	case "SUBTOTAL":
		v, ok = p.subtotal(args)
	case "NETWORKDAYS", "WORKDAY":
		v, ok = p.workdayFunction(fn, args)
	case "NPV", "IRR":
		v, ok = p.flow(fn, args)
	case "CONCAT", "TEXTJOIN":
		v, ok = p.joinTexts(fn, args)
	case "COUNTBLANK":
		v, ok = p.countBlank(args)
	case "LARGE", "SMALL", "PERCENTILE", "PERCENTILE.INC", "QUARTILE", "QUARTILE.INC":
		v, ok = p.ranked(fn, args)
	case "RANK", "RANK.EQ":
		v, ok = p.rank(args)
	case "GCD", "LCM":
		v, ok = p.divisors(fn == "GCD", args), true
	default:
		return fval{}, false, false
	}
	return v, true, ok && p.e.deep == nil && p.e.err == nil
}

// ranked computes the functions that find a number of a range by its place
// among them, sorted.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes, of 1.5 to 7.5 by 1, 6.5 for
//     LARGE(…,2), 3.3 for PERCENTILE(…,0.3) and 3 for QUARTILE(…,1).
func (p *fparser) ranked(fn string, args []fval) (fval, bool) {
	if len(args) != 2 {
		return fval{}, false
	}
	nums, format, failed := p.sorted(args[0])
	a := &arguments{e: p.e, list: args}
	if failed != nil {
		a.failed = failed
	}
	k := a.number(1, 0)
	var x float64
	switch fn {
	case "LARGE", "SMALL":
		if k = math.Ceil(k); k < 1 || k > float64(len(nums)) {
			if !p.e.doc.ExcelRules {
				return errorValue(errValue), true
			}
			a.fail(errNum)
			break
		}
		if i := int(k); fn == "SMALL" { // fits int: at most the length
			x = nums[i-1]
		} else {
			x = nums[len(nums)-i]
		}
	default:
		if strings.HasPrefix(fn, "QUARTILE") {
			k = math.Trunc(k) / 4
		}
		if k < 0 || k > 1 || len(nums) == 0 {
			a.fail(errNum)
			break
		}
		x = quantile(nums, k)
	}
	switch {
	case a.refused:
		return fval{}, false
	case a.failed != nil:
		return fval{v: *a.failed}, true
	}
	v := numberValue(x)
	v.format = format
	return v, true
}

// divisors computes GCD, or LCM, of the whole parts of numbers.
func (p *fparser) divisors(greatest bool, args []fval) fval {
	for _, a := range args {
		if a.rng == nil && a.v.Kind == Text && a.row > 0 {
			return errorValue(errValue)
		}
	}
	nums, _, failed := p.numbers(args, numbersOf{})
	if failed != nil {
		return fval{v: *failed}
	}
	a, out := &arguments{e: p.e}, 0.0
	for i, n := range nums {
		if n = math.Floor(n); !(n >= 0 && n < 1<<53) {
			a.fail(errNum)
			return fval{v: *a.failed}
		}
		if i == 0 {
			out = n
			continue
		}
		x, y := out, n
		for y != 0 {
			x, y = y, math.Mod(x, y)
		}
		switch {
		case greatest:
			out = x
		case x == 0:
			out = 0
		default:
			if out = float64(out / x * n); out >= 1<<53 {
				// No later number brings it back to one that is exact.
				a.fail(errNum)
				return fval{v: *a.failed}
			}
		}
	}
	return numberValue(out)
}

// rank computes RANK: the place of a number among those of a range, from the
// largest or, when the third argument is not 0, from the smallest.
func (p *fparser) rank(args []fval) (fval, bool) {
	if len(args) < 2 || len(args) > 3 {
		return fval{}, false
	}
	a := &arguments{e: p.e, list: args}
	x, up := a.number(0, 0), a.number(2, 0) != 0
	if a.refused {
		return fval{}, false
	}
	nums, _, failed := p.sorted(args[1])
	if a.failed == nil {
		a.failed = failed
	}
	if a.failed != nil {
		return fval{v: *a.failed}, true
	}
	first, found := slices.BinarySearch(nums, x)
	if !found {
		return errorValue(errNA), true
	}
	if up {
		return numberValue(float64(first + 1)), true
	}
	after := first + sort.Search(len(nums)-first, func(i int) bool { return nums[first+i] > x })
	return numberValue(float64(len(nums) - after + 1)), true
}

// countBlank computes COUNTBLANK: the cells of a range that hold nothing or an
// empty text.
func (p *fparser) countBlank(args []fval) (fval, bool) {
	if len(args) != 1 {
		return fval{}, false
	}
	in, ok := args[0].ref()
	if !ok {
		return fval{}, false
	}
	rows, columns := in.size()
	n := float64(rows) * float64(columns)
	p.e.eachCell(&in, p.depth, func(v fval) bool {
		if v.v.Kind != Empty && (v.v.Kind != Text || v.v.Text != "") || p.e.zero(v) {
			n--
		}
		return true
	})
	return numberValue(n), true
}

// joinTexts computes CONCAT, the texts of its arguments one after another, and
// TEXTJOIN, with a text between them and, when its second argument is false,
// for the empty ones too.
func (p *fparser) joinTexts(fn string, args []fval) (fval, bool) {
	a := &arguments{e: p.e, list: args}
	sep, blanks := "", false
	if fn == "TEXTJOIN" {
		if len(args) < 3 {
			return fval{}, false
		}
		sep, blanks = a.text(0), !a.truth(1, true)
		args = args[2:]
	}
	var parts []string
	size := 0
	// add adds a text, and reports whether a cell still holds them all.
	add := func(s string) bool {
		if s != "" || blanks {
			parts = append(parts, s)
			size += len(s) + len(sep)
		}
		return size <= 4*maxCellText && len(parts) <= 4*maxCellText
	}
	for _, arg := range args {
		if a.failed != nil || a.refused {
			break
		}
		if arg.rng == nil {
			if arg.v.Kind == Error {
				a.failed = &arg.v
				break
			}
			add(p.e.text(arg.v))
			continue
		}
		rows, columns := arg.rng.size()
		// next is the place in the range of the cell after the last read:
		// those between are empty.
		next, fits := int64(0), true
		fill := func(to int64) {
			for ; blanks && fits && next < to; next++ {
				fits = add("")
			}
		}
		p.e.eachCell(arg.rng, p.depth, func(v fval) bool {
			at := int64(v.row-1-arg.rng.rg.FirstRow)*int64(columns) + int64(v.col-1-arg.rng.rg.FirstColumn)
			fill(at)
			if v.v.Kind == Error {
				a.failed = &v.v
				return false
			}
			fits = fits && add(p.e.text(v.v))
			next = at + 1
			return fits
		})
		if fill(int64(rows) * int64(columns)); !fits {
			return errorValue(errValue), true
		}
	}
	switch {
	case a.refused:
		return fval{}, false
	case a.failed != nil:
		return fval{v: *a.failed}, true
	}
	return a.join(parts, sep), true
}

// subtotalNames are the aggregates SUBTOTAL numbers from 1.
var subtotalNames = []string{"AVERAGE", "COUNT", "COUNTA", "MAX", "MIN", "PRODUCT", "STDEV", "STDEVP", "SUM", "VAR", "VARP"}

// subtotal computes SUBTOTAL (ECMA-376 Part 1, 18.17.7, SUBTOTAL): the
// aggregate its first argument numbers, of the cells of the others but those
// of a row a filter hides and those that hold a subtotal themselves; past 100
// the rows hidden by hand are left out too.
func (p *fparser) subtotal(args []fval) (fval, bool) {
	if len(args) < 2 {
		return fval{}, false
	}
	a := &arguments{e: p.e, list: args}
	kind := a.whole(0, 0)
	visible := kind > 100
	if visible {
		kind -= 100
	}
	if kind < 1 || kind > float64(len(subtotalNames)) {
		a.fail(errValue)
	}
	switch {
	case a.refused:
		return fval{}, false
	case a.failed != nil:
		return fval{v: *a.failed}, true
	}
	skip := func(v fval) bool {
		if v.sheet < 0 || v.sheet >= len(p.e.grids) || p.e.grids[v.sheet] == nil {
			return false
		}
		g := p.e.grids[v.sheet]
		if r := g.rows[v.row-1]; r != nil && (r.Filtered || visible && r.Hidden) {
			return true
		}
		cell := g.cell(v.row-1, v.col-1)
		return cell != nil && cell.Subtotal
	}
	refs := make([]fval, 0, len(args)-1)
	for _, arg := range args[1:] {
		at, ok := arg.ref()
		if !ok {
			return fval{}, false
		}
		refs = append(refs, fval{rng: &at})
	}
	fn := subtotalNames[int(kind)-1] // fits int: checked above
	if fn == "COUNTA" {
		n := 0
		for _, r := range refs {
			p.e.eachCell(r.rng, p.depth, func(v fval) bool {
				if p.e.holds(v) && !skip(v) {
					n++
				}
				return true
			})
		}
		return numberValue(float64(n)), true
	}
	nums, format, failed := p.numbers(refs, numbersOf{errors: fn == "COUNT", skip: skip})
	if failed != nil {
		return fval{v: *failed}, true
	}
	return p.e.aggregate(fn, nums, format), true
}

// CallsSubtotal reports whether the formula f calls SUBTOTAL.
func CallsSubtotal(f string) bool {
	return len(f) >= len("SUBTOTAL(") && strings.Contains(strings.ToUpper(f), "SUBTOTAL(")
}
