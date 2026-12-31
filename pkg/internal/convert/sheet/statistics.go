package sheet

import (
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// numbersOf says which cells [fparser.numbers] passes over.
type numbersOf struct {
	// errors passes over the errors, which are the result otherwise.
	errors bool
	// skip, when not nil, reports a cell of a range to pass over.
	skip func(v fval) bool
	// texts counts the logical values and, as 0, the texts of a range too.
	texts bool
	// each lists a number once for each row it stands for, in their order,
	// not with the number of them ([array.each]).
	each bool
}

// numberList are the numbers a function reads of its arguments.
type numberList struct {
	nums []float64
	// times holds how many times each of nums comes, nil when each comes once.
	times []float64
	// format is the number format of the first, and failed the error met, nil
	// for none.
	format string
	failed *Value
	// charged is what the list holds of the budget ([formulaEval.hold]).
	charged int64
}

// add adds n to l, times times, and reports whether the budget holds it.
func (e *formulaEval) add(l *numberList, n float64, times int) bool {
	weighs := times > 1 && l.times == nil
	if len(l.nums) == cap(l.nums) || weighs {
		// The list and the one it is copied from are held together.
		room, before := cap(l.nums), l.charged
		if len(l.nums) == room {
			room = max(64, 2*room)
		}
		size := int64(room) * 8
		if weighs || l.times != nil {
			size *= 2
		}
		if !e.hold(size) {
			return false
		}
		l.nums = append(make([]float64, 0, room), l.nums...)
		if weighs {
			l.times = make([]float64, 0, room)
			for range l.nums {
				l.times = append(l.times, 1)
			}
		} else if l.times != nil {
			l.times = append(make([]float64, 0, room), l.times...)
		}
		l.charged = size
		e.give(before)
	}
	if l.nums = append(l.nums, n); l.times != nil {
		l.times = append(l.times, float64(times))
	}
	return true
}

// count returns how many numbers l stands for.
func (l *numberList) count() float64 {
	if l.times == nil {
		return float64(len(l.nums))
	}
	n := 0.0
	for _, times := range l.times {
		n += times
	}
	return n
}

// weight returns how many times the number i of l comes.
func (l *numberList) weight(i int) float64 {
	if l.times == nil {
		return 1
	}
	return l.times[i]
}

// free gives back what l holds of the budget: nothing reads it again.
func (e *formulaEval) free(l *numberList) {
	e.give(l.charged)
	*l = numberList{}
}

// numbers returns the numbers of args, those of a range in its order, the
// format of the first, and the first error, with no number then: a range counts
// its numbers alone, and an argument that is a text the number it types, passed
// over when it is a reference to one cell. The caller frees the list
// ([formulaEval.free]).
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.3.1 computes 2 for PRODUCT, SUM and MEDIAN of
//     references to a cell of text and one of 2, and #VALUE! for SUM("nan";4).
func (p *fparser) numbers(args []fval, of numbersOf) (l numberList) {
	add := func(v fval, times int) bool {
		if l.format == "" {
			l.format = v.format
		}
		return p.e.add(&l, v.v.Number, times)
	}
	fail := func(v Value) numberList {
		p.e.free(&l)
		return numberList{failed: &v}
	}
	for _, a := range args {
		if a.multiple() {
			// Excel counts no logical value of an array.
			logical := !of.texts && p.e.doc.ExcelRules
			var failed *Value
			// last is where the numbers of the last row of an array start, and
			// rows how many it stands for.
			last, rows := len(l.nums), 1
			p.eachOf(a, func(v fval, times int) bool {
				if of.each && times > 1 {
					if rows == 1 {
						last, rows = len(l.nums), times
					}
					times = 1
				}
				if of.skip != nil && of.skip(v) || logical && v.v.Kind == Bool {
					// Excel passes over the logical values of a reference
					// (ECMA-376 Part 1, 18.17.7, SUM).
					return true
				}
				switch v.v.Kind {
				case Number, Bool:
					return add(v, times)
				case Error:
					if !of.errors {
						e := v.v
						failed = &e
						return false
					}
				case Empty:
					if p.e.zero(v) {
						return add(v, times)
					}
				case Text:
					if of.texts {
						return p.e.add(&l, 0, times)
					}
				}
				return true
			})
			if failed != nil {
				return fail(*failed)
			}
			for row := l.nums[last:]; rows > 1 && len(row) > 0; rows-- {
				for _, n := range row {
					if !p.e.live() || !p.e.add(&l, n, 1) {
						return l
					}
				}
			}
			continue
		}
		v := a.v
		if of.texts && (a.row > 0 || !p.e.doc.ExcelRules) && v.Kind == Text {
			p.e.add(&l, 0, 1)
			continue
		}
		if of.skip != nil && of.skip(a) || !of.texts && a.row > 0 && (v.Kind == Text || p.e.doc.ExcelRules && v.Kind == Bool) {
			// So it does the logical value of a reference to one cell, and
			// both applications its text.
			continue
		}
		switch v.Kind {
		case Number, Bool:
			add(a, 1)
		case Error:
			if !of.errors {
				return fail(v)
			}
		case Text:
			if of.errors {
				continue
			}
			n, ok := typedNumber(v.Text)
			if !ok {
				return fail(Value{Kind: Error, Text: errValue})
			}
			p.e.add(&l, n, 1)
		case Empty:
			if p.e.zero(a) {
				add(a, 1)
			}
		}
	}
	return l
}

// aggregateOf computes the aggregate fn of the numbers of args, or the error met
// among them.
func (p *fparser) aggregateOf(fn string, args []fval, of numbersOf) (fval, bool) {
	of.each = fn == "MEDIAN" || fn == "MODE"
	l := p.numbers(args, of)
	defer p.e.free(&l)
	if l.failed != nil {
		return fval{v: *l.failed}, true
	}
	v := p.e.aggregate(fn, &l)
	return v, p.e.err == nil
}

// aggregateNames names each aggregate by the name of [formulaEval.aggregate]:
// Excel 2010 names some again (ECMA-376 Part 1, 18.17.7).
var aggregateNames = map[string]string{
	"SUM": "SUM", "AVERAGE": "AVERAGE", "MIN": "MIN", "MAX": "MAX", "COUNT": "COUNT", "PRODUCT": "PRODUCT", "SUMSQ": "SUMSQ", "MEDIAN": "MEDIAN",
	"AVEDEV": "AVEDEV", "DEVSQ": "DEVSQ", "GEOMEAN": "GEOMEAN", "HARMEAN": "HARMEAN",
	"MODE": "MODE", "MODE.SNGL": "MODE", "STDEV": "STDEV", "STDEV.S": "STDEV", "STDEVP": "STDEVP", "STDEV.P": "STDEVP",
	"VAR": "VAR", "VAR.S": "VAR", "VARP": "VARP", "VAR.P": "VARP",
}

// textAggregates names the aggregates that count the logical values of a range as
// 1 and 0 and its texts as 0 (ECMA-376 Part 1, 18.17.7, AVERAGEA).
var textAggregates = map[string]string{
	"AVERAGEA": "AVERAGE", "MAXA": "MAX", "MINA": "MIN", "STDEVA": "STDEV", "STDEVPA": "STDEVP", "VARA": "VAR", "VARPA": "VARP",
}

// aggregate computes the function fn of l, whose numbers it may sort. MEDIAN and
// MODE read each as one ([numbersOf]).
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes 2.16024689946929 for STDEV of
//     1.5 to 7.5 by 1, 2 for its STDEVP and 4.5 for its MEDIAN, and 2 for
//     MODE(1,2,2,3,3).
func (e *formulaEval) aggregate(fn string, l *numberList) fval {
	out, nums, count, format := 0.0, l.nums, l.count(), l.format
	switch fn {
	case "SUM":
		out = e.sum(l)
	case "COUNT":
		out, format = count, ""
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
		for i, n := range nums {
			if times := l.weight(i); times > 1 {
				n = detmath.Pow(n, times)
			}
			out = float64(out * n)
		}
	case "SUMSQ":
		for i, n := range nums {
			out += float64(float64(n*n) * l.weight(i))
		}
	case "AVERAGE":
		if len(nums) == 0 {
			return errorValue(errDiv0)
		}
		out = e.sum(l) / count
	case "MEDIAN":
		if len(nums) == 0 {
			return errorValue(errNum)
		}
		slices.Sort(nums)
		out = quantile(nums, 0.5)
	case "AVEDEV", "DEVSQ":
		if len(nums) == 0 {
			return errorValue(errNum)
		}
		mean := l.mean()
		for i, n := range nums {
			if fn == "DEVSQ" {
				out += float64(float64((n-mean)*(n-mean)) * l.weight(i))
			} else {
				out += float64(math.Abs(n-mean) / count * l.weight(i))
			}
		}
		format = ""
	case "GEOMEAN", "HARMEAN":
		for i, n := range nums {
			switch {
			case n <= 0:
				return errorValue(errNum)
			case fn == "GEOMEAN":
				out += float64(detmath.Log(n) / count * l.weight(i))
			default:
				out += float64(1 / n * l.weight(i))
			}
		}
		if len(nums) == 0 {
			return errorValue(errNum)
		}
		if fn == "GEOMEAN" {
			out = detmath.Exp(out)
		} else {
			out = count / out
		}
	case "MODE":
		// The first of the numbers that come the most.
		size := int64(len(nums)) * 8
		if !e.hold(size) {
			return fval{}
		}
		defer e.give(size)
		sorted := slices.Clone(nums)
		slices.Sort(sorted)
		most, often := 1, sorted[:0]
		for i := 0; i < len(sorted); {
			n, first := sorted[i], i
			for i < len(sorted) && sorted[i] == n {
				i++
			}
			if i-first > most {
				most, often = i-first, often[:0]
			}
			if i-first == most {
				// It takes the place of a number counted.
				often = append(often, n)
			}
		}
		i := slices.IndexFunc(nums, func(n float64) bool { _, ok := slices.BinarySearch(often, n); return ok })
		if most == 1 {
			if e.doc.ExcelRules {
				return errorValue(errNA)
			}
			return errorValue(errValue)
		}
		out = nums[i]
	default:
		of := count
		if !strings.HasSuffix(fn, "P") {
			of--
		}
		if of < 1 {
			return errorValue(errDiv0)
		}
		mean := l.mean()
		for i, n := range nums {
			out += float64(float64((n-mean)*(n-mean)) * l.weight(i))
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

// mean returns the mean of the numbers of l.
func (l *numberList) mean() float64 {
	mean, count := 0.0, l.count()
	for i, n := range l.nums {
		mean += float64(n / count * l.weight(i))
	}
	return mean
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

// sorted returns the numbers of v in order, as [fparser.numbers] gives them: the
// caller changes none and does not free them. Those of a range are kept, so that a
// column of RANK or LARGE over one range sorts it once, and those of the last
// other argument until the formula is computed, or another is sorted.
func (p *fparser) sorted(v fval) numberList {
	if v.rng != nil {
		if s := p.e.sortedRanges[*v.rng]; s != nil {
			return *s
		}
	}
	if v.arr != nil && p.e.sortedOf == v.arr {
		return p.e.sortedArray
	}
	bound := p.e.bound
	l := p.numbers([]fval{v}, numbersOf{each: true})
	p.e.passed(len(l.nums))
	slices.Sort(l.nums)
	if v.rng != nil && p.e.bound == bound && p.e.deep == nil && p.e.err == nil && p.e.mem.Take(1, sharedValueCost, "formula results") {
		if p.e.sortedRanges == nil {
			p.e.sortedRanges = map[frange]*numberList{}
		}
		// It stays charged for the formulas after.
		p.e.arrayBytes -= l.charged
		l.charged = 0
		p.e.sortedRanges[*v.rng] = &l
		return l
	}
	p.e.free(&p.e.sortedArray)
	p.e.sortedOf, p.e.sortedArray = nil, l
	if p.e.deep == nil {
		p.e.sortedOf = v.arr
	}
	return l
}

// rangeFunction computes the functions that read ranges whole besides the
// aggregates and the lookups; false for arguments it does not read. known is
// false for the name of another function.
func (p *fparser) rangeFunction(fn string, args []fval) (v fval, known, ok bool) {
	switch fn {
	case "SUBTOTAL":
		v, ok = p.subtotal(args)
	case "AGGREGATE":
		v, ok = p.anyAggregate(args)
	case "SUMPRODUCT":
		v, ok = p.sumProduct(args)
	case "MMULT":
		v, ok = p.product(args)
	case "TRANSPOSE":
		v, ok = p.transposed(args)
	case "FREQUENCY":
		v, ok = p.frequency(args)
	case "NETWORKDAYS", "WORKDAY":
		v, ok = p.workdayFunction(fn, args)
	case "NPV", "IRR":
		v, ok = p.flow(fn, args)
	case "CONCAT", "TEXTJOIN":
		v, ok = p.joinTexts(fn, args)
	case "COUNTBLANK":
		v, ok = p.countBlank(args)
	case "LARGE", "SMALL", "PERCENTILE", "PERCENTILE.INC", "PERCENTILE.EXC", "QUARTILE", "QUARTILE.INC", "QUARTILE.EXC":
		v, ok = p.ranked(fn, args)
	case "RANK", "RANK.EQ", "RANK.AVG":
		v, ok = p.rank(args, fn == "RANK.AVG")
	case "PERCENTRANK", "PERCENTRANK.INC", "PERCENTRANK.EXC":
		v, ok = p.percentRank(args, fn == "PERCENTRANK.EXC")
	case "GCD", "LCM":
		v, ok = p.divisors(fn == "GCD", args), true
	default:
		if !pairFunctions[fn] {
			return fval{}, false, false
		}
		v, ok = p.pairFunction(fn, args)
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
	return p.rankedOf(fn, p.sorted(args[0]), args[1])
}

// rankedOf is ranked of the sorted numbers of l, or the error they hold, and the
// place at.
func (p *fparser) rankedOf(fn string, l numberList, at fval) (fval, bool) {
	a, nums := &arguments{e: p.e, list: []fval{at}, failed: l.failed}, l.nums
	k := a.number(0, 0)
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
		if strings.HasSuffix(fn, ".EXC") {
			if !p.e.doc.ExcelRules && (k*float64(len(nums)+1) < 1 || k*float64(len(nums)+1) > float64(len(nums))) {
				// Calc has an error of its own.
				return fval{}, false
			}
			// The place counts from the one before the first number to the
			// one after the last, which have none.
			n := float64(len(nums))
			if place := float64(k * (n + 1)); place < 1 || place > n {
				a.fail(errNum)
				break
			} else if k = 0; n > 1 {
				k = (place - 1) / (n - 1)
			}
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
	v.format = l.format
	return v, true
}

// divisors computes GCD, or LCM, of the whole parts of numbers.
func (p *fparser) divisors(greatest bool, args []fval) fval {
	for _, a := range args {
		if !a.multiple() && a.v.Kind == Text && a.row > 0 {
			return errorValue(errValue)
		}
	}
	l := p.numbers(args, numbersOf{})
	defer p.e.free(&l)
	if l.failed != nil {
		return fval{v: *l.failed}
	}
	a, out := &arguments{e: p.e}, 0.0
	for i, n := range l.nums {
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
// largest or, when the third argument is not 0, from the smallest. Equal numbers
// have the first of their places or, for mean, the mean of them.
func (p *fparser) rank(args []fval, mean bool) (fval, bool) {
	if len(args) < 2 || len(args) > 3 {
		return fval{}, false
	}
	a := &arguments{e: p.e, list: args}
	x, up := a.number(0, 0), a.number(2, 0) != 0
	if a.refused {
		return fval{}, false
	}
	l := p.sorted(args[1])
	nums := l.nums
	if a.failed == nil {
		a.failed = l.failed
	}
	if a.failed != nil {
		return fval{v: *a.failed}, true
	}
	first, found := slices.BinarySearch(nums, x)
	if !found {
		return errorValue(errNA), true
	}
	after := first + sort.Search(len(nums)-first, func(i int) bool { return nums[first+i] > x })
	at := len(nums) - after + 1
	if up {
		at = first + 1
	}
	if mean {
		return numberValue(float64(at) + float64(float64(after-first-1)/2)), true
	}
	return numberValue(float64(at)), true
}

// percentRank computes PERCENTRANK: the part of the numbers of a range under a
// number, or between the parts of its two neighbors, cut to the digits the third
// argument gives, 3 without one, where Calc rounds. Outside leaves room for a
// number before the first and one after the last.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/functions.ods holds 0.667 for PERCENTRANK, 4 numbers of
//     7 under the one looked up.
func (p *fparser) percentRank(args []fval, outside bool) (fval, bool) {
	if len(args) < 2 || len(args) > 3 {
		return fval{}, false
	}
	a := &arguments{e: p.e, list: args}
	l := p.sorted(args[0])
	nums := l.nums
	a.failed = l.failed
	x, digits := a.number(1, 0), a.whole(2, 3)
	switch {
	case a.refused:
		return fval{}, false
	case a.failed != nil:
		return fval{v: *a.failed}, true
	case digits < 1 || len(nums) == 0:
		return errorValue(errNum), true
	case !p.e.doc.ExcelRules && (x < nums[0] || x > nums[len(nums)-1]):
		return errorValue(errValue), true
	case x < nums[0] || x > nums[len(nums)-1]:
		return errorValue(errNA), true
	}
	at, found := slices.BinarySearch(nums, x)
	place, of := float64(at), float64(len(nums)-1)
	if !found {
		place += (x-nums[at-1])/(nums[at]-nums[at-1]) - 1
	}
	if outside {
		place, of = place+1, of+2
	}
	if of == 0 {
		return numberValue(1), true
	}
	return numberValue(roundTo(place/of, digits, !p.e.doc.ExcelRules)), true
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
		if s != "" || blanks && sep != "" {
			parts = append(parts, s)
			size += len(s) + len(sep)
		}
		return size <= 4*maxCellText && len(parts) <= 4*maxCellText
	}
	for _, arg := range args {
		if a.failed != nil || a.refused {
			break
		}
		if arg.arr != nil && !p.e.doc.ExcelRules {
			// Calc reads an array column by column.
			a.refused = true
			break
		}
		if !arg.multiple() {
			if arg.v.Kind == Error {
				a.failed = &arg.v
				break
			}
			add(p.e.text(arg.v))
			continue
		}
		in, _ := cellsOf(arg)
		rows, columns := in.size()
		// next is the place in the range of the cell after the last read:
		// those between are empty.
		next, fits := int64(0), true
		fill := func(to int64) {
			for ; blanks && sep != "" && fits && next < to && p.e.live(); next++ {
				fits = add("")
			}
		}
		p.eachIn(&in, func(v fval) bool {
			at := int64(v.row-1-in.rg.FirstRow)*int64(columns) + int64(v.col-1-in.rg.FirstColumn)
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
	return p.aggregated(subtotalNames[int(kind)-1], args[1:], numbersOf{}, func(v fval) bool { // fits int: checked above
		if p.e.grid(v.sheet) == nil {
			return false
		}
		g := p.e.grid(v.sheet)
		if r := g.rows[v.row-1]; r != nil && (r.Filtered || visible && r.Hidden) {
			return true
		}
		cell := g.cell(v.row-1, v.col-1)
		return cell != nil && cell.Subtotal
	})
}

// aggregated computes the aggregate fn of the references args, but for the cells
// skip reports and, when of says so, the errors; false for an argument that is no
// reference.
func (p *fparser) aggregated(fn string, args []fval, of numbersOf, skip func(v fval) bool) (fval, bool) {
	refs := make([]fval, 0, len(args))
	for _, arg := range args {
		at, ok := arg.ref()
		if !ok {
			return fval{}, false
		}
		refs = append(refs, fval{rng: &at})
	}
	if fn == "COUNTA" {
		n := 0
		for _, r := range refs {
			p.e.eachCell(r.rng, p.depth, func(v fval) bool {
				if p.e.holds(v) && !skip(v) && (!of.errors || v.v.Kind != Error) {
					n++
				}
				return true
			})
		}
		return numberValue(float64(n)), true
	}
	of.errors, of.skip = of.errors || fn == "COUNT", skip
	return p.aggregateOf(fn, refs, of)
}

// aggregateKinds are the functions AGGREGATE numbers from 1: from LARGE on they
// take an array and a place in it.
var aggregateKinds = append(slices.Clone(subtotalNames), "MEDIAN", "MODE", "LARGE", "SMALL", "PERCENTILE.INC", "QUARTILE.INC", "PERCENTILE.EXC", "QUARTILE.EXC")

// anyAggregate computes AGGREGATE (MS-XLSX, 2.2.2; ODF 1.3 Part 4 has none): the
// function its first argument numbers, of the cells of the others but those its
// second names: below 4 the subtotals, for an odd number those of the hidden
// rows, and for 2, 3, 6 and 7 the errors. It is false for cells of a row a filter
// hides that the second argument does not leave out.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/functions-excel-2010.xlsx, saved by Excel, holds the
//     results of 174 formulas that call it.
func (p *fparser) anyAggregate(args []fval) (fval, bool) {
	if len(args) < 3 {
		return fval{}, false
	}
	a := &arguments{e: p.e, list: args}
	kind, option := a.whole(0, 0), a.whole(1, 0)
	if kind < 1 || kind > float64(len(aggregateKinds)) || option < 0 || option > 7 {
		a.fail(errValue)
	}
	if a.refused || a.failed != nil {
		return a.outcome()
	}
	leaves := int(option) // fits int: checked above
	of := numbersOf{errors: leaves&2 != 0}
	filtered := false
	skip := func(v fval) bool {
		if v.row == 0 || p.e.grid(v.sheet) == nil {
			return false
		}
		g := p.e.grid(v.sheet)
		if r := g.rows[v.row-1]; r != nil && r.Hidden {
			if leaves&1 != 0 {
				return true
			}
			filtered = filtered || r.Filtered
		}
		cell := g.cell(v.row-1, v.col-1)
		return leaves < 4 && cell != nil && cell.Subtotal
	}
	fn := aggregateKinds[int(kind)-1] // fits int: checked above
	if int(kind) <= len(subtotalNames)+2 {
		v, ok := p.aggregated(fn, args[2:], of, skip)
		return v, ok && !filtered
	}
	if len(args) != 4 {
		return fval{}, false
	}
	if _, ok := args[2].ref(); ok {
		of.skip = skip
	}
	of.each = true
	l := p.numbers(args[2:3], of)
	defer p.e.free(&l)
	p.e.passed(len(l.nums))
	slices.Sort(l.nums)
	if filtered {
		return fval{}, false
	}
	if p.several(args[3]) {
		return p.lift(args[3:], func(int) bool { return true }, func(at []fval) (fval, bool) { return p.rankedOf(fn, l, at[0]) })
	}
	return p.rankedOf(fn, l, args[3])
}

// CallsSubtotal reports whether the formula f calls SUBTOTAL, or AGGREGATE,
// which leave each other out.
func CallsSubtotal(f string) bool {
	for {
		name, rest, ok := strings.Cut(f, "(")
		if !ok {
			return false
		}
		if endsFold(name, "SUBTOTAL") || endsFold(name, "AGGREGATE") {
			return true
		}
		f = rest
	}
}

// endsFold reports whether s ends with suffix, whatever the case of either.
func endsFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}
