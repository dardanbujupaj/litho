package numfmt

import (
	"bytes"
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
)

// figureSpace is what a "?" placeholder without a digit shows.
const figureSpace = " "

// maxDenominatorDigits is how many placeholders of a fraction's denominator
// widen the search for the closest fraction, denominators up to 9,999,999;
// the others pad. Not a DoS guard: two fractions of such denominators lie
// 1e-14 apart or more, and a float64 tells little finer ones apart.
const maxDenominatorDigits = 7

// maxConvergents caps the continued fraction terms [approximate] reads.
// Anti-DoS guard, not spec-mandated: a double's continued fraction ends
// within about 40 terms.
const maxConvergents = 64

// mantissa locates the parts of a number section.
type mantissa struct {
	// dot is the index of the decimal point, exp of the exponent, both
	// len(toks) when absent.
	dot, exp int
	// intDigits and decDigits count the placeholders before and after the
	// point.
	intDigits, decDigits int
	// group reports a thousands separator between integer placeholders;
	// scale counts the scaling commas.
	group bool
	scale int
	// role marks each comma: 0 literal, 1 grouping, 2 scaling.
	role    []uint8
	percent int
	// intHash reports a '#' among the integer placeholders.
	intHash bool
	// expDigits counts the placeholders of the exponent.
	expDigits int
}

// maxPowerOfTen bounds the powers of ten a scientific mantissa is divided
// by: 10^±307 are normal float64 values. Not a DoS guard: past it the
// decimal point moves instead ([appendFloat]).
const maxPowerOfTen = 307

// analyse returns the layout of the number section's tokens.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/NumberFormatTests.xlsx, saved by Excel, holds 1.2 for
//     1234567 in the format #,.#, and spreadsheet/NumberFormatApproxTests.xlsx
//     1e5 for 123456.789 in #,e-#.
func (s *section) analyse() mantissa {
	m := mantissa{dot: len(s.toks), exp: len(s.toks), role: make([]uint8, len(s.toks))}
	for i, t := range s.toks {
		if t.kind == tExp && m.exp == len(s.toks) {
			m.exp = i
		}
	}
	for i := 0; i < m.exp; i++ {
		if s.toks[i].kind == tDot {
			m.dot = i
			break
		}
	}
	for i, t := range s.toks {
		switch {
		case t.kind == tDigit && i < min(m.dot, m.exp):
			m.intDigits++
			if t.text == "#" {
				m.intHash = true
			}
		case t.kind == tDigit && i > m.dot && i < m.exp:
			m.decDigits++
		case t.kind == tDigit && i > m.exp:
			m.expDigits++
		case t.kind == tPercent:
			m.percent++
		}
	}
	// The outermost placeholders decide every comma's role, found once: a
	// scan per comma costs the square of the code's length.
	first, last, lastInt := m.exp, -1, -1
	for i := 0; i < m.exp; i++ {
		if s.toks[i].kind == tDigit {
			first, last = min(first, i), i
			if i < m.dot {
				lastInt = i
			}
		}
	}
	for i := 0; i < m.exp; i++ {
		if s.toks[i].kind != tComma {
			continue
		}
		before, after := first < i, last > i
		// Excel divides by a comma that ends the placeholders before the
		// point as well, but not a number in scientific notation.
		if s.excel && i < m.dot {
			after = lastInt > i
		}
		switch {
		case before && after && i < m.dot:
			m.role[i] = 1
			m.group = true
		case before && !after:
			m.role[i] = 2
			if !s.excel || m.exp == len(s.toks) {
				m.scale++
			}
		}
	}
	return m
}

// fixed formats x by a section of digit placeholders, in scientific
// notation when it has an exponent.
//
// # Corpus evidence
//
//   - litho/xlsx numfmt_custom: Excel prints 0 in ##0.0E+0 as 000.0E+0,
//     and 1234.5 as 1.2E+3.
func (s *section) fixed(x float64, first bool) Result {
	neg := x < 0 && first
	x = math.Abs(x)
	m := &s.num
	scientific := m.exp < len(s.toks)
	x, shift := scaled(x, m.percent, m.scale)
	var numBuf [maxNumberBytes]byte
	num, e := numBuf[:0], 0
	switch {
	case scientific && x != 0:
		if s.excel {
			x = significant15(x)
		}
		num, e = m.appendMantissa(num, x, shift)
	case x == 0:
		num = appendFloat(num, 0, 0, fmtF, m.decDigits, false)
	default:
		var buf [maxDigits]byte
		v, digits, pexp := significantParts(buf[:0], x)
		num = appendDecimal(num, digits, pexp+shift, v < 0x1p53, fmtF, m.decDigits, false)
	}
	ip, dp, _ := bytes.Cut(num, []byte("."))
	ip = bytes.TrimLeft(ip, "0")
	if s.excel && scientific && x == 0 {
		// Excel shows a zero in scientific notation with a 0 at every
		// integer placeholder, a "#" as well.
		ip = appendZeros(nil, m.intDigits)
	}
	var buf [maxNumberBytes]byte
	b := buf[:0]
	r := Result{Numeric: true}
	if neg && len(bytes.TrimLeft(ip, "0"))+len(bytes.TrimLeft(dp, "0")) > 0 {
		b = append(b, '-')
	}
	// Without a decimal point, the integer part ends at the exponent.
	b = s.appendInt(b, &r, ip, 0, min(m.dot, m.exp), m.role, m.group)
	if m.dot < len(s.toks) {
		b = s.appendDecimals(b, &r, dp)
	}
	if scientific {
		b = append(b, 'E')
		if e < 0 {
			b = append(b, '-')
		} else if s.toks[m.exp].text == "+" {
			b = append(b, '+')
		}
		b = appendPadded(b, int64(absInt(e)), m.expDigits)
		for _, t := range s.toks[m.exp+1:] {
			b = s.appendOther(b, &r, t)
		}
	}
	r.Text = string(b)
	return r
}

// scaled returns x, not negative, times 100 for each of percent signs and
// over 1,000 for each of commas, as a number and the power of ten it is still
// to be multiplied by: 0, but for a value no float64 holds.
func scaled(x float64, percent, commas int) (float64, int) {
	shift := 0
	for range percent {
		if y := x * 100; math.IsInf(y, 0) {
			shift += 2
		} else {
			x = y
		}
	}
	for range commas {
		if y := x / 1000; x != 0 && (shift > 0 || y < minNormal) {
			shift -= 3
		} else {
			x = y
		}
	}
	return x, shift
}

// minNormal is the least float64 that holds all its digits.
const minNormal = 0x1p-1022

// appendMantissa appends the mantissa of x times 10^shift in scientific
// notation, x positive and finite, with the decimals of the layout, and
// returns its exponent: a multiple of the integer placeholders where one is
// a "#" (engineering notation), else the one that fills them. b is empty.
func (m *mantissa) appendMantissa(b []byte, x float64, shift int) ([]byte, int) {
	// width is the most digits before the point, step what the exponent
	// moves by.
	width, step := max(m.intDigits, 1), 1
	e := int(math.Floor(detmath.Log10(x))) + shift // fits int: a finite x has a decimal exponent within ±324
	if m.intDigits > 1 && m.intHash {
		step = m.intDigits
		e = floorDiv(e, step) * step // fits int: a multiple of step, at most maxCodeBytes, next to e
	} else {
		e -= width - 1
	}
	if shift == 0 && absInt(e) <= maxPowerOfTen && width <= maxPowerOfTen {
		if roundTo(x/detmath.Pow(10, float64(e)), m.decDigits) >= detmath.Pow(10, float64(width)) {
			e += step
		}
		return appendFloat(b, x/detmath.Pow(10, float64(e)), 0, fmtF, m.decDigits, false), e
	}
	num := appendFloat(b, x, shift-e, fmtF, m.decDigits, false)
	if ip, _, _ := bytes.Cut(num, []byte(".")); len(ip) > width {
		// The decimals rounded the mantissa up to one more digit.
		e += step
		num = appendFloat(b, x, shift-e, fmtF, m.decDigits, false)
	}
	return num, e
}

// appendPadded appends v, padded with zeros to n digits.
func appendPadded(b []byte, v int64, n int) []byte {
	var buf [20]byte // the digits and the sign of an int64
	digits := strconv.AppendInt(buf[:0], v, 10)
	return append(appendZeros(b, n-len(digits)), digits...)
}

// appendInt appends the tokens [from, to) of the section, the integer
// part, with the digits ip spread over the placeholders from the right,
// the excess with the first, grouped by three when group is set.
func (s *section) appendInt(b []byte, r *Result, ip []byte, from, to int, role []uint8, group bool) []byte {
	n := 0
	for _, t := range s.toks[from:to] {
		if t.kind == tDigit {
			n++
		}
	}
	// run is where the digits after the last literal start in b.
	run, k := len(b), 0
	for i := from; i < to; i++ {
		t := s.toks[i]
		switch {
		case t.kind == tDigit:
			// The k-th placeholder from the left shows the digit at
			// len(ip) - (n - k), the first one every digit before it too.
			pos := len(ip) - (n - k)
			switch {
			case k == 0 && pos >= 0:
				b = append(b, ip[:pos+1]...)
			case pos >= 0:
				b = append(b, ip[pos])
			case t.text == "0":
				b = append(b, '0')
			case t.text == "?":
				b = append(b, figureSpace...)
			}
			k++
		case t.kind == tComma && role != nil && role[i] != 0:
		default:
			if group {
				b = s.groupDigits(b, run)
			}
			b = s.appendOther(b, r, t)
			run = len(b)
		}
	}
	if group {
		b = s.groupDigits(b, run)
	}
	return b
}

// groupDigits writes the thousands separator into the digits that end b
// from the byte from on: between each group of three from the right, or
// in a locale that groups by three then two, between the first group of
// three and each group of two after it (LibreOffice's digit grouping,
// utl::DigitGroupingIterator). Excel groups by three in every locale.
//
// # Corpus evidence
//
//   - litho/xlsx: intl_scripts prints 1234567.89 in
//     [$-4000439]#,##,##0.00, a hi-IN section, as १,२३४,५६७.८९.
func (s *section) groupDigits(b []byte, from int) []byte {
	digits := 0
	for _, c := range b[from:] {
		if isASCIIDigit(rune(c)) {
			digits++
		}
	}
	if digits <= 3 {
		return b
	}
	sep := s.group()
	indian := s.loc != nil && s.loc.indian && !s.excel
	var buf [maxNumberBytes]byte
	run := append(buf[:0], b[from:]...)
	b = b[:from]
	rest := digits
	for _, c := range run {
		if isASCIIDigit(rune(c)) {
			if rest < digits && (!indian && rest%3 == 0 || indian && rest >= 3 && (rest-3)%2 == 0) {
				b = append(b, sep...)
			}
			rest--
		}
		b = append(b, c)
	}
	return b
}

// appendDecimals appends the decimal point and the tokens after it up to
// the exponent, the decimal digits dp over the placeholders: trailing
// zeros of '#' placeholders dropped, of '?' ones shown as figure spaces.
// The point is dropped too when no decimal shows (LibreOffice writes 3
// for 3 in #.##), but under Excel's rules ([Format.Excel]), where Excel
// writes 3.
//
// # Corpus evidence
//
//   - poi/xlsx spreadsheet/52348.xlsx: Excel prints 0 and 1000 in the
//     format #0.# as "0." and "1000.".
func (s *section) appendDecimals(b []byte, r *Result, dp []byte) []byte {
	m := &s.num
	// The decimals from kept on are zeros no "0" holds.
	kept, shown := m.decDigits, false
	for i := m.exp - 1; i > m.dot; i-- {
		t := s.toks[i]
		if t.kind != tDigit {
			continue
		}
		if t.text == "0" || kept <= len(dp) && dp[kept-1] != '0' {
			shown = true
			break
		}
		kept--
		shown = shown || t.text == "?"
	}
	if shown || m.decDigits == 0 || s.excel {
		b = append(b, s.decimal()...)
	}
	k := 0
	for i := m.dot + 1; i < m.exp; i++ {
		t := s.toks[i]
		switch {
		case t.kind == tDigit:
			switch {
			case k < kept && k < len(dp):
				b = append(b, dp[k])
			case k < kept:
				b = append(b, '0')
			case t.text == "?":
				b = append(b, figureSpace...)
			}
			k++
		case t.kind == tComma && m.role[i] != 0:
		default:
			b = s.appendOther(b, r, t)
		}
	}
	return b
}

// appendOther appends a token that is not a placeholder.
func (s *section) appendOther(b []byte, r *Result, t token) []byte {
	switch t.kind {
	case tLit:
		return s.appendLit(b, r, t)
	case tPercent:
		return append(b, '%')
	case tComma:
		return append(b, s.group()...)
	case tFill:
		r.setFill(t, len(b))
	case tSlash:
		return append(b, '/')
	case tDot:
		return append(b, s.decimal()...)
	case tAt:
	case tGeneral:
		return append(b, "General"...)
	case tDigit, tExp, tDate, tAMPM, tAP, tSecFrac:
	}
	return b
}

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// fractionLayout is what a fraction section's tokens say.
type fractionLayout struct {
	// The numerator is the run of placeholders [numFrom, slash) right before
	// the bar, the denominator the placeholders or digits (slash, denTo)
	// after it.
	numFrom, slash, denTo int
	// den is a denominator the code states, 0 for none; else places are the
	// denominator's placeholders and maxDen the largest they search.
	den, maxDen int64
	places      string
	// rest is the literal text the last digit of den is followed by in its
	// token.
	rest string
	// hasInt reports an integer part before the numerator; blank is how
	// many spaces stand for the fraction of a whole number.
	hasInt bool
	blank  int
}

// analyseFraction returns the layout of the fraction section's tokens.
func (s *section) analyseFraction() fractionLayout {
	l := fractionLayout{slash: -1}
	for i, t := range s.toks {
		if t.kind == tSlash {
			l.slash = i
			break
		}
	}
	l.numFrom = l.slash
	for l.numFrom > 0 && s.toks[l.numFrom-1].kind == tDigit {
		l.numFrom--
	}
	l.denTo = l.slash + 1
	fixedDen := ""
scan:
	for ; l.denTo < len(s.toks); l.denTo++ {
		t := s.toks[l.denTo]
		switch {
		case t.kind == tDigit && fixedDen != "" && t.text == "0" && l.places == "":
			// The 0 of 105 is a digit, not a placeholder.
			fixedDen += t.text
		case t.kind == tDigit:
			l.places += t.text
		case t.kind == tLit && t.text != "" && isASCIIDigit(rune(t.text[0])) && l.places == "":
			n := 0
			for n < len(t.text) && isASCIIDigit(rune(t.text[n])) {
				n++
			}
			fixedDen += t.text[:n]
			if n < len(t.text) {
				l.rest = t.text[n:]
				l.denTo++
				break scan
			}
		default:
			break scan
		}
	}
	if fixedDen != "" {
		fixedDen += strings.Repeat("0", strings.Count(l.places, "0"))
		l.places = ""
		// A denominator of 0, or past an int64, counts as 1.
		d, err := strconv.ParseInt(fixedDen, 10, 64)
		if err != nil || d <= 0 {
			d = 1
		}
		l.den = d
	}
	l.maxDen = 1
	for range min(len(l.places), maxDenominatorDigits) {
		l.maxDen *= 10
	}
	l.maxDen--
	for _, t := range s.toks[:l.numFrom] {
		l.hasInt = l.hasInt || t.kind == tDigit
	}
	for _, t := range s.toks[l.numFrom:l.denTo] {
		switch t.kind {
		case tDigit, tSlash:
			l.blank++
		case tLit:
			l.blank += len(t.text)
		case tDot, tComma, tPercent, tExp, tDate, tAMPM, tAP, tSecFrac, tAt, tFill, tGeneral:
		}
	}
	return l
}

// fraction formats x by a fraction section: an optional integer part,
// the numerator's placeholders, the bar and the denominator's
// placeholders or fixed digits.
func (s *section) fraction(x float64, first bool) Result {
	neg := x < 0 && first
	x = math.Abs(x)
	l := &s.frac
	ip, fr := 0.0, x
	if l.hasInt {
		ip = math.Floor(x)
		fr = x - ip
	}
	var num, den int64
	// big is a numerator past the integers a float holds exactly, written as
	// the float's digits, 0 for none: a value of no integer part and no
	// fraction it can show, which an int64 may not hold.
	big := 0.0
	switch {
	case l.den > 0:
		den = l.den
		if n := math.Floor(float64(fr*float64(den)) + 0.5); n < maxExactInteger {
			num = int64(n) // fits int64: under 2^53, checked above
		} else {
			num, big = 1, n
		}
	case fr >= maxExactInteger:
		num, den, big = 1, 1, fr
	default:
		num, den = approximate(fr, l.maxDen, s.excel)
	}
	if l.hasInt && num == den && den > 0 {
		ip++
		num = 0
	}
	if neg && ip == 0 && num == 0 {
		neg = false
	}
	r := Result{Numeric: true}
	var buf, numBuf [maxNumberBytes]byte
	b := buf[:0]
	if neg {
		b = append(b, '-')
	}
	if l.hasInt {
		digits := numBuf[:0]
		if ip != 0 || num == 0 {
			digits = strconv.AppendFloat(digits, ip, 'f', 0, 64)
		}
		b = s.appendInt(b, &r, digits, 0, l.numFrom, nil, false)
	}
	if l.hasInt && num == 0 {
		// A whole number leaves the fraction blank.
		for range l.blank {
			b = append(b, ' ')
		}
	} else {
		digits := numBuf[:0]
		if big != 0 {
			digits = strconv.AppendFloat(digits, big, 'f', 0, 64)
		} else {
			digits = strconv.AppendInt(digits, num, 10)
		}
		b = s.appendInt(b, &r, digits, l.numFrom, l.slash, nil, false)
		b = append(b, '/')
		digits = strconv.AppendInt(numBuf[:0], den, 10)
		b = append(b, digits...)
		for i := len(digits); i < len(l.places); i++ {
			switch l.places[i] {
			case '?':
				b = append(b, figureSpace...)
			case '0':
				b = append(b, '0')
			}
		}
	}
	b = append(b, l.rest...)
	for _, t := range s.toks[l.denTo:] {
		b = s.appendOther(b, &r, t)
	}
	r.Text = string(b)
	return r
}

// maxExactInteger is 2^53, past which a float holds no fraction and not
// every integer: a fraction's numerator from there is the float's digits.
const maxExactInteger = 1 << 53

// approximate returns the fraction closest to x in [0, 1] whose
// denominator is at most maxDen, by the convergents and semiconvergents
// of its continued fraction; under Excel's rules, when excel is set, the
// last convergent within the bound, which Excel shows where a
// semiconvergent lies closer.
//
// # Corpus evidence
//
//   - litho/xlsx: numfmt_builtin shows 0.4567 as "1/2" under "# ?/?",
//     where 4/9, a semiconvergent, lies closer, and as "37/81" under
//     "# ??/??", the last convergent of a denominator under 100;
//     1234.567 as "1234 4/7" and "1234 55/97".
func approximate(x float64, maxDen int64, excel bool) (int64, int64) {
	if maxDen < 1 {
		maxDen = 1
	}
	if x <= 0 {
		return 0, 1
	}
	if x > 1 {
		// The numerator stays within an int64. A float64 that large holds
		// no finer fraction.
		maxDen = int64(min(float64(maxDen), (1<<62)/x)) // fits int64: at most maxDen, exact in a float64
	}
	p0, q0, p1, q1 := int64(0), int64(1), int64(1), int64(0)
	v := x
	bestP, bestQ := int64(math.Floor(x+0.5)), int64(1)
	bestErr := math.Abs(x - float64(bestP))
	for range maxConvergents {
		a := math.Floor(v)
		if q1 > 0 {
			// k is the largest term whose denominator keeps within the
			// bound: a larger one leaves its semiconvergent.
			if k := (maxDen - q0) / q1; a > float64(k) {
				if k > 0 && !excel {
					ps, qs := k*p1+p0, k*q1+q0
					if math.Abs(x-float64(ps)/float64(qs)) < bestErr {
						bestP, bestQ = ps, qs
					}
				}
				break
			}
		}
		ai := int64(a) // fits int64: at most x at the first term, else at most maxDen
		p2, q2 := ai*p1+p0, ai*q1+q0
		if e := math.Abs(x - float64(p2)/float64(q2)); e < bestErr {
			bestP, bestQ, bestErr = p2, q2, e
		}
		p0, q0, p1, q1 = p1, q1, p2, q2
		f := v - a
		if f < 1e-12 {
			break
		}
		v = 1 / f
	}
	return bestP, bestQ
}
