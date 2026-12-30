package sheet

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// maxRateSteps caps the steps that look for a rate, RATE's and IRR's: past
// them the search has not found one. Anti-DoS guard: a search that does not
// converge would never end, and Newton's method near a rate takes a few steps.
const maxRateSteps = 100

// paymentFunctionOf returns the function of a loan or an annuity fn names, or
// SLN, one without compute for another name (ODF 1.3 Part 4, 6.12). Those of a
// loan take a rate for a period, the number of periods, the payment of each,
// the value now and the value at the end, and whether the payments come first
// in their period.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes -1073.64324602428 for
//     PMT(0.05/12,360,200000), -59777.1458511878 for PV(0.08/12,240,500),
//     2581.40337406014 for FV(0.06/12,10,-200,-500,1) and -64.5332989183138
//     for IPMT(0.1/12,2,36,8000,0,1).
func paymentFunctionOf(fn string) function {
	switch fn {
	case "PMT":
		return function{3, 5, func(a *arguments) fval {
			return a.finite(payment(a.number(0, 0), a.number(1, 0), a.number(2, 0), a.number(3, 0), a.first(4)))
		}}
	case "PV", "FV":
		return function{3, 5, func(a *arguments) fval {
			rate, n, pay, other, first := a.number(0, 0), a.number(1, 0), a.number(2, 0), a.number(3, 0), a.first(4)
			grown, paid := growth(rate, n, first)
			if fn == "FV" {
				return a.finite(-(float64(other*grown) + float64(pay*paid)))
			}
			return a.finite(-(other + float64(pay*paid)) / grown)
		}}
	case "NPER":
		return function{3, 5, func(a *arguments) fval {
			rate, pay, now, end, first := a.number(0, 0), a.number(1, 0), a.number(2, 0), a.number(3, 0), a.first(4)
			if rate == 0 {
				return a.finite(-(now + end) / pay)
			}
			pay = float64(pay * (1 + float64(rate*first)))
			ratio := (pay - float64(end*rate)) / (pay + float64(now*rate))
			if !(ratio > 0) || rate <= -1 {
				return a.fail(errNum)
			}
			return a.finite(detmath.Log(ratio) / detmath.Log(1+rate))
		}}
	case "IPMT", "PPMT":
		return function{4, 6, func(a *arguments) fval {
			rate, period, n, now, end, first := a.number(0, 0), a.number(1, 0), a.number(2, 0), a.number(3, 0), a.number(4, 0), a.first(5)
			if period < 1 || period > n {
				return a.fail(errNum)
			}
			pay := payment(rate, n, now, end, first)
			interest := 0.0
			if first == 0 || period > 1 {
				// What is owed as the period starts bears the interest.
				grown, paid := growth(rate, period-1, first)
				interest = -float64((float64(now*grown)+float64(pay*paid))*rate) / (1 + float64(rate*first))
			}
			if fn == "IPMT" {
				return a.finite(interest)
			}
			return a.finite(pay - interest)
		}}
	case "SLN":
		return function{3, 3, func(a *arguments) fval {
			if a.number(2, 0) == 0 {
				return errorValue(errDiv0)
			}
			return a.finite((a.number(0, 0) - a.number(1, 0)) / a.number(2, 0))
		}}
	case "RATE":
		return function{3, 6, func(a *arguments) fval {
			n, pay, now, end, first := a.number(0, 0), a.number(1, 0), a.number(2, 0), a.number(3, 0), a.first(4)
			if n <= 0 {
				return a.fail(errNum)
			}
			rate, ok := root(a.number(5, 0.1), func(rate float64) float64 {
				grown, paid := growth(rate, n, first)
				return float64(now*grown) + float64(pay*paid) + end
			})
			if !ok {
				return a.fail(errNum)
			}
			v := a.finite(rate)
			v.percent = true
			return v
		}}
	}
	return function{}
}

// first returns 1 when the argument i says that payments come first in their
// period, else 0.
func (a *arguments) first(i int) float64 {
	if a.number(i, 0) != 0 {
		return 1
	}
	return 0
}

// finite returns x, an amount, #NUM! when no number stands for it.
func (a *arguments) finite(x float64) fval {
	if !numeric.Finite(x) {
		return a.fail(errNum)
	}
	return numberValue(x)
}

// growth returns what 1 is worth after n periods at rate, and what n payments
// of 1 are, at the start of each period when first is 1.
func growth(rate, n, first float64) (grown, paid float64) {
	if rate == 0 {
		return 1, n
	}
	grown = detmath.Pow(1+rate, n)
	return grown, float64((1 + float64(rate*first)) * (grown - 1) / rate)
}

// payment returns the payment that brings the value now to end in n periods.
func payment(rate, n, now, end, first float64) float64 {
	grown, paid := growth(rate, n, first)
	return -(float64(now*grown) + end) / paid
}

// root looks for the rate, above -1, where value is 0, from the guess rate by
// Newton's method, its slope taken between two close rates.
func root(rate float64, value func(rate float64) float64) (float64, bool) {
	const near = 1e-6
	for range maxRateSteps {
		v := value(rate)
		slope := (value(rate+near) - value(rate-near)) / (2 * near)
		if !numeric.Finite(v) || !numeric.Finite(slope) || slope == 0 {
			return 0, false
		}
		next := rate - v/slope
		if next <= -1 {
			next = (rate - 1) / 2
		}
		if math.Abs(next-rate) < 1e-13*max(1, math.Abs(next)) {
			return next, true
		}
		rate = next
	}
	return 0, false
}

// flow computes NPV of a rate and the amounts that follow it, or IRR, the rate
// that makes those of its first argument worth nothing now; false for
// arguments it does not read.
func (p *fparser) flow(fn string, args []fval) (fval, bool) {
	if len(args) == 0 {
		return fval{}, false
	}
	a := &arguments{e: p.e, list: args}
	rate, amounts := 0.1, args[:1]
	if fn == "NPV" {
		rate, amounts = a.number(0, 0), args[1:]
	} else if len(args) > 1 {
		rate = a.number(1, 0)
	}
	if len(args) > 2 && fn == "IRR" || len(amounts) == 0 || a.refused {
		return fval{}, false
	}
	l := p.numbers(amounts, numbersOf{each: true})
	defer p.e.free(&l)
	nums := l.nums
	if l.failed != nil && a.failed == nil {
		a.failed = l.failed
	}
	if a.failed != nil {
		return fval{v: *a.failed}, true
	}
	value := func(rate float64) float64 {
		if p.e.passed(len(nums)); p.e.err != nil {
			return math.NaN()
		}
		total := 0.0
		for i := len(nums) - 1; i >= 0; i-- {
			total = (total + nums[i]) / (1 + rate)
		}
		return total
	}
	if fn == "NPV" {
		if rate == -1 {
			return errorValue(errDiv0), true
		}
		v := numberValue(value(rate))
		v.format = l.format
		return v, true
	}
	up, down := false, false
	for _, n := range nums {
		up, down = up || n > 0, down || n < 0
	}
	if rate, ok := root(rate, value); ok && up && down {
		v := numberValue(rate)
		v.percent = true
		return v, true
	}
	return errorValue(errNum), true
}
