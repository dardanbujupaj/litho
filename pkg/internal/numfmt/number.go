package numfmt

import (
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
}

// maxPowerOfTen bounds the powers of ten a scientific mantissa is divided
// by: 10^±307 are normal float64 values. Not a DoS guard: past it the
// decimal point moves instead ([formatShifted]).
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
		case t.kind == tPercent:
			m.percent++
		}
	}
	// The outermost placeholders decide every comma's role, found once: a
	// scan per comma costs the square of the code's length at each value.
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
	m := s.analyse()
	x, shift := scaled(x, m.percent, m.scale)
	if m.exp == len(s.toks) || s.excel {
		x = significant15(x)
	}
	var str string
	e := 0
	if m.exp < len(s.toks) && x != 0 {
		str, e = m.scientific(x, shift)
	} else {
		str = formatShifted(x, shift, fmtF, m.decDigits, false)
	}
	ip, dp, _ := strings.Cut(str, ".")
	ip = strings.TrimLeft(ip, "0")
	if s.excel && m.exp < len(s.toks) && x == 0 {
		// Excel shows a zero in scientific notation with a 0 at every
		// integer placeholder, a "#" as well.
		ip = strings.Repeat("0", m.intDigits)
	}
	if neg && strings.Trim(ip+dp, "0") == "" {
		neg = false
	}
	var b strings.Builder
	r := Result{Numeric: true}
	if neg {
		b.WriteByte('-')
	}
	// Without a decimal point, the integer part ends at the exponent.
	s.writeInt(&b, &r, ip, 0, min(m.dot, m.exp), m.role, m.group)
	if m.dot < len(s.toks) {
		s.writeDecimals(&b, &r, dp, m)
	}
	if m.exp < len(s.toks) {
		t := s.toks[m.exp]
		b.WriteByte('E')
		if e < 0 {
			b.WriteByte('-')
		} else if t.text == "+" {
			b.WriteByte('+')
		}
		nd := 0
		for i := m.exp + 1; i < len(s.toks); i++ {
			if s.toks[i].kind == tDigit {
				nd++
			}
		}
		writePadded(&b, int64(absInt(e)), nd)
		for i := m.exp + 1; i < len(s.toks); i++ {
			s.writeOther(&b, &r, s.toks[i])
		}
	}
	r.Text = b.String()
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

// scientific returns the mantissa of x times 10^shift, x positive and finite,
// with the decimals of the layout, and its exponent: a multiple of the
// integer placeholders where one is a "#" (engineering notation), else the
// one that fills them.
func (m *mantissa) scientific(x float64, shift int) (string, int) {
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
		return formatFloat(x/detmath.Pow(10, float64(e)), fmtF, m.decDigits, false), e
	}
	str := formatShifted(x, shift-e, fmtF, m.decDigits, false)
	if ip, _, _ := strings.Cut(str, "."); len(ip) > width {
		// The decimals rounded the mantissa up to one more digit.
		e += step
		str = formatShifted(x, shift-e, fmtF, m.decDigits, false)
	}
	return str, e
}

// writePadded writes v, padded with zeros to n digits.
func writePadded(b *strings.Builder, v int64, n int) {
	str := strconv.FormatInt(v, 10)
	for range n - len(str) {
		b.WriteByte('0')
	}
	b.WriteString(str)
}

// writeInt writes the tokens [from, to) of the section, the integer
// part, with the digits ip spread over the placeholders from the right,
// the excess with the first, grouped by three when group is set.
func (s *section) writeInt(b *strings.Builder, r *Result, ip string, from, to int, role []uint8, group bool) {
	n := 0
	for i := from; i < to; i++ {
		if s.toks[i].kind == tDigit {
			n++
		}
	}
	var out strings.Builder
	k := 0
	for i := from; i < to; i++ {
		t := s.toks[i]
		switch {
		case t.kind == tDigit:
			// The k-th placeholder from the left shows the digit at
			// len(ip) - (n - k), the first one every digit before it too.
			pos := len(ip) - (n - k)
			switch {
			case k == 0 && pos >= 0:
				out.WriteString(ip[:pos+1])
			case pos >= 0:
				out.WriteByte(ip[pos])
			case t.text == "0":
				out.WriteByte('0')
			case t.text == "?":
				out.WriteString(figureSpace)
			}
			k++
		case t.kind == tComma && role != nil && role[i] != 0:
		default:
			if out.Len() > 0 {
				s.writeGrouped(b, out.String(), group)
				out.Reset()
			}
			s.writeOther(b, r, t)
		}
	}
	if out.Len() > 0 {
		s.writeGrouped(b, out.String(), group)
	}
}

// writeGrouped writes the digits run d, with the thousands separator
// between each group of three digits from the right when group is set, or
// in a locale that groups by three then two, between the first group of
// three and each group of two after it (LibreOffice's digit grouping,
// utl::DigitGroupingIterator). Excel groups by three in every locale.
//
// # Corpus evidence
//
//   - litho/xlsx: intl_scripts prints 1234567.89 in
//     [$-4000439]#,##,##0.00, a hi-IN section, as १,२३४,५६७.८९.
func (s *section) writeGrouped(b *strings.Builder, d string, group bool) {
	if !group {
		b.WriteString(d)
		return
	}
	sep := s.group()
	indian := s.loc != nil && s.loc.indian && !s.excel
	digits := 0
	for _, c := range d {
		if c >= '0' && c <= '9' {
			digits++
		}
	}
	seen := 0
	for _, c := range d {
		if c >= '0' && c <= '9' {
			rest := digits - seen
			if seen > 0 && (!indian && rest%3 == 0 || indian && rest >= 3 && (rest-3)%2 == 0) {
				b.WriteString(sep)
			}
			seen++
		}
		b.WriteRune(c)
	}
}

// writeDecimals writes the decimal point and the tokens after it up to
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
func (s *section) writeDecimals(b *strings.Builder, r *Result, dp string, m mantissa) {
	type place struct {
		tok   int
		digit byte
		show  string
	}
	var places []place
	k := 0
	for i := m.dot + 1; i < m.exp; i++ {
		if s.toks[i].kind == tDigit {
			d := byte('0')
			if k < len(dp) {
				d = dp[k]
			}
			places = append(places, place{tok: i, digit: d, show: string(d)})
			k++
		}
	}
	trailing := true
	shown := false
	for j := len(places) - 1; j >= 0; j-- {
		p := &places[j]
		ph := s.toks[p.tok].text
		if trailing && p.digit == '0' && ph != "0" {
			if ph == "#" {
				p.show = ""
			} else {
				p.show = figureSpace
				shown = true
			}
			continue
		}
		trailing = false
		shown = true
	}
	if shown || m.decDigits == 0 || s.excel {
		b.WriteString(s.decimal())
	}
	pi := 0
	for i := m.dot + 1; i < m.exp; i++ {
		t := s.toks[i]
		if t.kind == tDigit {
			b.WriteString(places[pi].show)
			pi++
			continue
		}
		if t.kind == tComma && m.role[i] != 0 {
			continue
		}
		s.writeOther(b, r, t)
	}
}

// writeOther writes a token that is not a placeholder.
func (s *section) writeOther(b *strings.Builder, r *Result, t token) {
	switch t.kind {
	case tLit:
		r.writeLit(b, t, s.excel)
	case tPercent:
		b.WriteByte('%')
	case tComma:
		b.WriteString(s.group())
	case tFill:
		r.setFill(t, b.Len())
	case tSlash:
		b.WriteByte('/')
	case tDot:
		b.WriteString(s.decimal())
	case tAt:
	case tGeneral:
		b.WriteString("General")
	case tDigit, tExp, tDate, tAMPM, tAP, tSecFrac:
	}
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

// fraction formats x by a fraction section: an optional integer part,
// the numerator's placeholders, the bar and the denominator's
// placeholders or fixed digits.
func (s *section) fraction(x float64, first bool) Result {
	neg := x < 0 && first
	x = math.Abs(x)
	slash := -1
	for i, t := range s.toks {
		if t.kind == tSlash {
			slash = i
			break
		}
	}
	// The numerator is the run of placeholders right before the bar.
	numFrom := slash
	for numFrom > 0 && s.toks[numFrom-1].kind == tDigit {
		numFrom--
	}
	// The denominator is the run of placeholders or digits after it.
	denTo := slash + 1
	fixedDen := ""
	denPlaces := ""
	rest := ""
scan:
	for ; denTo < len(s.toks); denTo++ {
		t := s.toks[denTo]
		switch {
		case t.kind == tDigit && fixedDen != "" && t.text == "0" && denPlaces == "":
			// The 0 of 105 is a digit, not a placeholder.
			fixedDen += t.text
		case t.kind == tDigit:
			denPlaces += t.text
		case t.kind == tLit && t.text != "" && isASCIIDigit(rune(t.text[0])) && denPlaces == "":
			n := 0
			for n < len(t.text) && isASCIIDigit(rune(t.text[n])) {
				n++
			}
			fixedDen += t.text[:n]
			if n < len(t.text) {
				rest = t.text[n:]
				denTo++
				break scan
			}
		default:
			break scan
		}
	}
	if fixedDen != "" {
		fixedDen += strings.Map(func(r rune) rune {
			if r == '0' {
				return r
			}
			return -1
		}, denPlaces)
		denPlaces = ""
	}
	hasInt := false
	for i := 0; i < numFrom; i++ {
		hasInt = hasInt || s.toks[i].kind == tDigit
	}
	ip, fr := 0.0, x
	if hasInt {
		ip = math.Floor(x)
		fr = x - ip
	}
	var num, den int64
	// big holds the digits of a numerator past the integers a float holds
	// exactly, written as the float's: a value of no integer part and no
	// fraction it can show, which an int64 may not hold.
	var big string
	switch {
	case fixedDen != "":
		// A denominator of 0, or past an int64, counts as 1.
		d, err := strconv.ParseInt(fixedDen, 10, 64)
		if err != nil || d <= 0 {
			d = 1
		}
		den = d
		if n := math.Floor(float64(fr*float64(d)) + 0.5); n < maxExactInteger {
			num = int64(n) // fits int64: under 2^53, checked above
		} else {
			num, big = 1, strconv.FormatFloat(n, 'f', 0, 64)
		}
	case fr >= maxExactInteger:
		num, den, big = 1, 1, strconv.FormatFloat(fr, 'f', 0, 64)
	default:
		maxDen := int64(1)
		for range min(len(denPlaces), maxDenominatorDigits) {
			maxDen *= 10
		}
		num, den = approximate(fr, maxDen-1, s.excel)
	}
	if hasInt && num == den && den > 0 {
		ip++
		num = 0
	}
	if neg && ip == 0 && num == 0 {
		neg = false
	}
	r := Result{Numeric: true}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	ipStr := strconv.FormatFloat(ip, 'f', 0, 64)
	if ip == 0 {
		ipStr = ""
		if num == 0 {
			ipStr = "0"
		}
	}
	if hasInt {
		s.writeInt(&b, &r, ipStr, 0, numFrom, nil, false)
	}
	if hasInt && num == 0 {
		// A whole number leaves the fraction blank.
		width := 0
		for i := numFrom; i < denTo; i++ {
			switch s.toks[i].kind {
			case tDigit, tSlash:
				width++
			case tLit:
				width += len(s.toks[i].text)
			case tDot, tComma, tPercent, tExp, tDate, tAMPM, tAP, tSecFrac, tAt, tFill, tGeneral:
			}
		}
		b.WriteString(strings.Repeat(" ", width))
	} else {
		ns := strconv.FormatInt(num, 10)
		if big != "" {
			ns = big
		}
		var nb strings.Builder
		from := len(r.Blanks)
		s.writeInt(&nb, &r, ns, numFrom, slash, nil, false)
		// The numerator's blanks sit after what b already holds.
		for i := from; i < len(r.Blanks); i++ {
			r.Blanks[i].Start += b.Len()
			r.Blanks[i].End += b.Len()
		}
		b.WriteString(nb.String())
		b.WriteByte('/')
		ds := strconv.FormatInt(den, 10)
		b.WriteString(ds)
		for i := len(ds); i < len(denPlaces); i++ {
			switch denPlaces[i] {
			case '?':
				b.WriteString(figureSpace)
			case '0':
				b.WriteByte('0')
			}
		}
	}
	b.WriteString(rest)
	for i := denTo; i < len(s.toks); i++ {
		s.writeOther(&b, &r, s.toks[i])
	}
	r.Text = b.String()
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
