package sheet

import (
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// The error values the functions give besides those of the operators.
const (
	errNA  = "#N/A"
	errNum = "#NUM!"
	// errArgument is what Calc shows for an argument out of its range.
	errArgument = "Err:502"
)

// function is a function of single values: the fewest and the most arguments
// it takes, -1 for any number, and what computes it. Of an array where it takes
// one value it computes each element ([formulaEval.elementwise]).
type function struct {
	least, most int
	compute     func(a *arguments) fval
}

// functionOf returns the function of single values fn names, one without
// compute for another name (ECMA-376 Part 1, 18.17.7; ODF 1.3 Part 4, 6).
func functionOf(fn string) function {
	for _, of := range []func(string) function{textFunctionOf, numberFunctionOf, dateFunctionOf, paymentFunctionOf, baseFunctionOf} {
		if f := of(fn); f.compute != nil {
			return f
		}
	}
	switch fn {
	case "IFERROR", "IFNA":
		return function{2, 2, func(a *arguments) fval {
			v := a.list[0]
			if v.multiple() {
				a.refused = true
			}
			if v.v.Kind == Error && (fn == "IFERROR" || v.v.Text == errNA) {
				return a.pick(1)
			}
			return v
		}}
	case "IFS":
		return function{2, -1, (*arguments).ifs}
	case "NA":
		return function{0, 0, func(*arguments) fval { return errorValue(errNA) }}
	case "ISBLANK", "ISERR", "ISERROR", "ISLOGICAL", "ISNA", "ISNONTEXT", "ISNUMBER", "ISTEXT":
		return function{1, 1, func(a *arguments) fval {
			if a.list[0].multiple() {
				a.refused = true
			}
			v := a.list[0].v
			switch fn {
			case "ISNUMBER":
				// A logical value is a number to Calc.
				return boolValue(v.Kind == Number || v.Kind == Bool && !a.e.doc.ExcelRules)
			case "ISBLANK":
				return boolValue(!a.e.holds(a.list[0]))
			case "ISERR":
				return boolValue(v.Kind == Error && v.Text != errNA)
			case "ISERROR":
				return boolValue(v.Kind == Error)
			case "ISLOGICAL":
				return boolValue(v.Kind == Bool)
			case "ISNA":
				return boolValue(v.Kind == Error && v.Text == errNA)
			case "ISNONTEXT":
				return boolValue(v.Kind != Text)
			}
			return boolValue(v.Kind == Text)
		}}
	case "TYPE":
		return function{1, 1, func(a *arguments) fval {
			switch {
			case a.list[0].arr != nil:
				return numberValue(64)
			case a.list[0].rng != nil, !a.e.doc.ExcelRules && (a.list[0].row > 0 || a.list[0].v.Kind == Bool):
				// Calc gives 1 for a logical value and 8 for a formula.
				a.refused = true
			}
			return numberValue(map[Kind]float64{Empty: 1, Number: 1, Text: 2, Bool: 4, Error: 16}[a.list[0].v.Kind])
		}}
	case "ERROR.TYPE":
		return function{1, 1, func(a *arguments) fval {
			v := a.list[0].v
			i := slices.Index(errorCodes, v.Text)
			if v.Kind != Error {
				return errorValue(errNA)
			}
			// Excel numbers more errors than a formula gives here, and Calc
			// has its own.
			a.refused = i < 0
			return numberValue(float64(i + 1))
		}}
	case "ISREF":
		return function{1, 1, func(a *arguments) fval {
			_, ok := a.list[0].ref()
			return boolValue(ok)
		}}
	case "N":
		return function{1, 1, func(a *arguments) fval {
			v := a.value(0)
			if v.Kind != Number && v.Kind != Bool {
				return numberValue(0)
			}
			return numberValue(v.Number)
		}}
	}
	return function{}
}

// ifs computes IFS: the value after the first condition that holds.
func (a *arguments) ifs() fval {
	if len(a.list)%2 != 0 {
		a.refused = true
		return fval{}
	}
	for i := 0; i < len(a.list); i += 2 {
		if holds := a.truth(i, false); a.failed != nil || a.refused {
			return fval{}
		} else if holds {
			return a.pick(i + 1)
		}
	}
	return errorValue(errNA)
}

// arguments are those a call gives a [function], read one by one: the first
// error met is the result of the call.
type arguments struct {
	e    *formulaEval
	list []fval
	// stored reports whether the file holds a result for the cell that makes
	// the call ([fparser.stored]): false for the formula of a rule, which has
	// none to keep.
	stored func() bool
	// failed is the error the call gives, nil for none.
	failed *Value
	// refused marks a call with an argument litho does not read: a range
	// where a single value goes, a date or a price typed as a text.
	refused bool
}

// elementwise reports whether the function fn reads its argument i as one value,
// and so element by element where it is an array. The others read their ranges
// whole, as SUM does.
func (e *formulaEval) elementwise(fn string, i int) bool {
	if first, ok := conditionalFunctions[fn]; ok {
		return i > first && (i-first)%2 == 1
	}
	switch fn {
	case "ABS", "INT", "ISEVEN", "ISODD", "MOD", "ROUND", "HOUR", "MINUTE", "SECOND", "DAY", "MONTH", "YEAR", "WEEKDAY", "NOT":
		return true
	case "ISREF", "N", "T", "TYPE":
		return false
	}
	return e.function(fn).compute != nil
}

// callFunction computes f of args, false when it does not take them.
func (p *fparser) callFunction(f function, args []fval) (fval, bool) {
	if len(args) < f.least || f.most >= 0 && len(args) > f.most {
		return fval{}, false
	}
	a := &arguments{e: p.e, list: args, stored: func() bool { return p.stored() && !p.given }}
	v, size := f.compute(a), 0
	for _, arg := range args {
		size += len(arg.v.Text)
	}
	p.e.worked(size + len(v.v.Text))
	switch {
	case a.refused:
		return fval{}, false
	case a.failed != nil:
		return fval{v: *a.failed}, true
	case v.v.Kind == Empty:
		return numberValue(0), true
	}
	return v, true
}

// fail makes code the result of the call, unless an argument read before is
// an error; Calc has one error for every argument out of its range.
func (a *arguments) fail(code string) fval {
	if !a.e.doc.ExcelRules {
		code = errArgument
	}
	if a.failed == nil {
		a.failed = &Value{Kind: Error, Text: code}
	}
	return fval{}
}

// given reports whether the argument i is given, and not left out between two
// separators.
func (a *arguments) given(i int) bool {
	return i < len(a.list) && (a.list[i].multiple() || a.list[i].row > 0 || a.list[i].v.Kind != Empty)
}

// pick returns the argument i as the result of the call.
func (a *arguments) pick(i int) fval {
	if a.list[i].multiple() {
		a.refused = true
	}
	return a.list[i]
}

// value returns the value of the argument i, empty when it is not given.
func (a *arguments) value(i int) Value {
	switch {
	case i >= len(a.list):
		return Value{}
	case a.list[i].multiple():
		a.refused = true
		return Value{}
	}
	v := a.list[i].v
	if v.Kind == Error && a.failed == nil {
		a.failed = &v
	}
	return v
}

// number returns the number the argument i gives, other when it is not given.
// A text that types a number counts as that number, and one with no digit is
// an error; another may be a date or a price, which the application reads by
// the language of its user: the call is refused.
func (a *arguments) number(i int, other float64) float64 {
	if i >= len(a.list) {
		return other
	}
	v := a.value(i)
	switch v.Kind {
	case Number, Bool:
		return v.Number
	case Text:
		if n, ok := typedNumber(v.Text); ok {
			return n
		}
		if strings.ContainsAny(v.Text, "0123456789") {
			a.refused = true
		} else if a.failed == nil {
			a.failed = &Value{Kind: Error, Text: errValue}
		}
	case Empty, Error:
	}
	return 0
}

// whole returns the whole part of the argument i, other when it is not given.
func (a *arguments) whole(i int, other float64) float64 {
	return math.Trunc(a.number(i, other))
}

// truth returns the truth of the argument i, other when it is not given.
func (a *arguments) truth(i int, other bool) bool {
	if i >= len(a.list) {
		return other
	}
	n, err := a.e.condition(a.value(i))
	if err != nil && a.failed == nil {
		a.failed = err
	}
	return n != 0
}

// text returns the text of the argument i, "" when it is not given.
func (a *arguments) text(i int) string {
	if i >= len(a.list) {
		return ""
	}
	return a.e.text(a.value(i))
}

// numberValue returns the number x as the value of a formula, #NUM! for one
// no cell holds.
func numberValue(x float64) fval {
	if !numeric.Finite(x) {
		return errorValue(errNum)
	}
	return fval{v: Value{Kind: Number, Number: x}}
}

// boolValue returns b as the value of a formula.
func boolValue(b bool) fval {
	if b {
		return fval{v: Value{Kind: Bool, Number: 1}}
	}
	return fval{v: Value{Kind: Bool}}
}

// errorValue returns the error code as the value of a formula.
func errorValue(code string) fval { return fval{v: Value{Kind: Error, Text: code}} }

// numberFunctionOf returns the mathematical function fn names, one without
// compute for another name.
func numberFunctionOf(fn string) function {
	// of is a function of one number.
	of := func(compute func(x float64) float64) function {
		return function{1, 1, func(a *arguments) fval { return numberValue(compute(a.number(0, 0))) }}
	}
	// within is one of the numbers ok holds for.
	within := func(ok func(x float64) bool, compute func(x float64) float64) function {
		return function{1, 1, func(a *arguments) fval {
			x := a.number(0, 0)
			if !ok(x) {
				return a.fail(errNum)
			}
			return numberValue(compute(x))
		}}
	}
	positive := func(x float64) bool { return x > 0 }
	inverse := func(compute func(x float64) float64) function {
		return of(func(x float64) float64 {
			if math.Abs(x) > 1 {
				return math.NaN()
			}
			return compute(x)
		})
	}
	switch fn {
	case "SQRT":
		return within(func(x float64) bool { return x >= 0 }, math.Sqrt)
	case "EXP":
		return of(detmath.Exp)
	case "LN":
		return within(positive, detmath.Log)
	case "LOG10":
		return within(positive, detmath.Log10)
	case "LOG":
		return function{1, 2, (*arguments).logarithm}
	case "POWER":
		return function{2, 2, func(a *arguments) fval {
			return a.e.arith('^', numberValue(a.number(0, 0)), numberValue(a.number(1, 0)))
		}}
	case "SINH", "COSH", "TANH":
		return of(func(x float64) float64 { return hyperbolic(fn, x) })
	case "ASINH":
		return of(inverseSinh)
	case "ACOSH":
		return within(func(x float64) bool { return x >= 1 }, func(x float64) float64 {
			return detmath.Log(x + math.Sqrt(float64((x-1)*(x+1))))
		})
	case "ATANH":
		return within(func(x float64) bool { return math.Abs(x) < 1 }, func(x float64) float64 {
			return detmath.Log((1+x)/(1-x)) / 2
		})
	case "SQRTPI":
		return within(func(x float64) bool { return x >= 0 }, func(x float64) float64 { return math.Sqrt(float64(x * math.Pi)) })
	case "PI":
		return function{0, 0, func(*arguments) fval { return numberValue(math.Pi) }}
	case "SIN":
		return of(detmath.Sin)
	case "COS":
		return of(detmath.Cos)
	case "TAN":
		return of(detmath.Tan)
	case "ASIN":
		return inverse(detmath.Asin)
	case "ACOS":
		return inverse(detmath.Acos)
	case "ATAN":
		return of(detmath.Atan)
	case "ATAN2":
		return function{2, 2, func(a *arguments) fval {
			x, y := a.number(0, 0), a.number(1, 0)
			if x == 0 && y == 0 && a.e.doc.ExcelRules {
				return errorValue(errDiv0)
			}
			return numberValue(detmath.Atan2(y, x))
		}}
	case "RADIANS":
		return of(func(x float64) float64 { return x / 180 * math.Pi })
	case "DEGREES":
		return of(func(x float64) float64 { return x / math.Pi * 180 })
	case "SIGN":
		return of(func(x float64) float64 {
			switch {
			case x > 0:
				return 1
			case x < 0:
				return -1
			}
			return 0
		})
	case "TRUNC", "ROUNDDOWN", "ROUNDUP":
		least := 2
		if fn == "TRUNC" {
			least = 1
		}
		return function{least, 2, func(a *arguments) fval {
			return numberValue(roundTo(a.number(0, 0), a.whole(1, 0), fn == "ROUNDUP"))
		}}
	case "EVEN", "ODD":
		return of(func(x float64) float64 {
			n := math.Ceil(math.Abs(x))
			if odd := math.Mod(n, 2) != 0; odd != (fn == "ODD") {
				n++
			}
			return math.Copysign(n, x) + 0
		})
	case "CEILING", "FLOOR":
		return function{2, 2, func(a *arguments) fval { return a.multiple(fn == "CEILING") }}
	case "CEILING.ODF", "FLOOR.ODF":
		return function{1, 3, func(a *arguments) fval {
			// A step of the other sign is an error in some releases of Calc.
			if x, step := a.number(0, 0), a.number(1, 1); x*step < 0 {
				a.refused = true
			}
			return functionOf(strings.TrimSuffix(fn, "ODF") + "MATH").compute(a)
		}}
	case "CEILING.MATH", "FLOOR.MATH":
		return function{1, 3, func(a *arguments) fval {
			x, step := a.number(0, 0), math.Abs(a.number(1, 1))
			// The third argument turns the rounding of a negative
			// number round.
			return numberValue(multipleOf(x, step, (fn == "CEILING.MATH") != (x < 0 && a.number(2, 0) != 0)))
		}}
	case "CEILING.PRECISE", "ISO.CEILING", "FLOOR.PRECISE":
		return function{1, 2, func(a *arguments) fval {
			return numberValue(multipleOf(a.number(0, 0), math.Abs(a.number(1, 1)), fn != "FLOOR.PRECISE"))
		}}
	case "MROUND":
		return function{2, 2, func(a *arguments) fval {
			x, step := a.number(0, 0), a.number(1, 0)
			switch {
			case x == 0 || step == 0:
				return numberValue(0)
			case x < 0 != (step < 0) && a.e.doc.ExcelRules:
				return a.fail(errNum)
			}
			return numberValue(float64(math.Round(excelDigits(x/step)) * step))
		}}
	case "QUOTIENT":
		return function{2, 2, func(a *arguments) fval {
			x, y := a.number(0, 0), a.number(1, 0)
			if y == 0 {
				return errorValue(errDiv0)
			}
			return numberValue(math.Trunc(x / y))
		}}
	case "FACT":
		// 171! is past the largest float64.
		return within(func(x float64) bool { return x >= 0 && x < 171 }, func(x float64) float64 {
			n := 1.0
			for i := 2.0; i <= x; i++ {
				n = float64(n * i)
			}
			return n
		})
	case "PERMUT":
		return function{2, 2, func(a *arguments) fval {
			n, k := a.whole(0, 0), a.whole(1, 0)
			if n <= 0 || k < 0 || k > n || n > math.MaxInt32 {
				return a.fail(errNum)
			}
			c := 1.0
			for i := 0.0; i < k && numeric.Finite(c); i++ {
				c = float64(c * (n - i))
			}
			return numberValue(c)
		}}
	case "COMBIN":
		return function{2, 2, func(a *arguments) fval {
			n, k := a.whole(0, 0), a.whole(1, 0)
			if n < 0 || k < 0 || k > n || n > math.MaxInt32 {
				return a.fail(errNum)
			}
			c := 1.0
			for i := 1.0; i <= min(k, n-k) && numeric.Finite(c); i++ {
				c = math.Round(float64(c*(n-min(k, n-k)+i)) / i)
			}
			return numberValue(c)
		}}
	}
	return function{}
}

// hyperbolic computes the hyperbolic function fn of x: by its series next to 0,
// where the exponentials cancel.
func hyperbolic(fn string, x float64) float64 {
	if fn == "COSH" {
		grown := detmath.Exp(math.Abs(x))
		return (grown + 1/grown) / 2
	}
	y := math.Abs(x)
	if y < 0.5 {
		sinh, term := y, y
		for i := 2.0; i < 20; i += 2 {
			term = float64(term*y) * y / float64(i*(i+1))
			sinh += term
		}
		if fn == "TANH" {
			sinh /= hyperbolic("COSH", y)
		}
		return math.Copysign(sinh, x)
	}
	grown := detmath.Exp(y)
	if fn == "SINH" {
		return math.Copysign((grown-1/grown)/2, x)
	}
	if y > 20 {
		return math.Copysign(1, x)
	}
	return math.Copysign((grown-1/grown)/(grown+1/grown), x)
}

// inverseSinh computes ASINH of x: by its series next to 0, where the logarithm
// loses the digits of x.
func inverseSinh(x float64) float64 {
	y := math.Abs(x)
	square := float64(y * y)
	if y < 0.1 {
		sum, term := y, y
		for i := 1.0; i < 20; i += 2 {
			term = -float64(float64(term*square)*i) / (i + 1)
			sum += term / (i + 2)
		}
		return math.Copysign(sum, x)
	}
	if y > 1e8 {
		return math.Copysign(detmath.Log(y)+math.Ln2, x)
	}
	return math.Copysign(detmath.Log(y+math.Sqrt(square+1)), x)
}

// logarithm computes LOG of a number, to the base 10 or to another.
func (a *arguments) logarithm() fval {
	x, base := a.number(0, 0), a.number(1, 10)
	switch {
	case x <= 0 || base <= 0:
		return a.fail(errNum)
	case base == 1:
		return a.fail(errDiv0)
	case base == 10:
		return numberValue(detmath.Log10(x))
	}
	return numberValue(excelDigits(detmath.Log(x) / detmath.Log(base)))
}

// roundTo cuts x to places decimals, away from zero when up is set: x counts
// in the 15 significant digits both applications hold a number in.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes 115 for
//     ROUNDDOWN(1.15*100,0), a product just under it, 1.1 for ROUNDUP(1.1,1)
//     and 31500 for ROUNDUP(31415.9,-2).
func roundTo(x, places float64, up bool) float64 {
	p := detmath.Pow(10, math.Abs(places))
	n := float64(math.Abs(x) * p)
	if places < 0 {
		n = math.Abs(x) / p
	}
	if !numeric.Finite(n) || p == 0 {
		return x
	}
	if n = excelDigits(n); up {
		n = math.Ceil(n)
	} else {
		n = math.Floor(n)
	}
	switch {
	case n == 0:
		return 0
	case places < 0:
		n = float64(n * p)
	default:
		n /= p
	}
	return math.Copysign(n, x)
}

// multiple computes CEILING, and FLOOR when up is not set: the multiple of the
// second argument next to the first, up or down for a positive step, away from
// zero or towards it for a negative one.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes -4 for CEILING(-2.5,-2), -2
//     for CEILING(-2.5,2), -2 for FLOOR(-2.5,-2) and -4 for FLOOR(-2.5,2), and
//     1.5 for CEILING(1.5,0.1).
func (a *arguments) multiple(up bool) fval {
	x, step := a.number(0, 0), a.number(1, 0)
	switch {
	case x == 0 || step == 0 && up:
		return numberValue(0)
	case step == 0:
		return a.fail(errDiv0)
	case x > 0 && step < 0:
		return a.fail(errNum)
	}
	return numberValue(multipleOf(x, step, up))
}

// multipleOf returns the multiple of step next to x, 0 for a step of 0.
func multipleOf(x, step float64, up bool) float64 {
	if step == 0 {
		return 0
	}
	n := excelDigits(x / step)
	if up {
		n = math.Ceil(n)
	} else {
		n = math.Floor(n)
	}
	return float64(n*step) + 0
}
