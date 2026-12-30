package numfmt

import (
	"bytes"
	"math"
	"strconv"
)

// floatFormat is a notation of [appendFloat], after rtl_math_StringFormat
// (LibreOffice sal/rtl/strtmpl.hxx, doubleToString).
type floatFormat uint8

const (
	// fmtF is fixed point.
	fmtF floatFormat = iota
	// fmtE2 is scientific with an exponent of at least two digits.
	fmtE2
	// fmtE is scientific with an exponent of at least three digits.
	fmtE
	// fmtAuto is fixed point for exponents in (-15, 15), else fmtE.
	fmtAuto
)

// maxDecimals stands for rtl_math_DecimalPlaces_Max: as many decimals as
// the notation's significance gives.
const maxDecimals = math.MaxInt32

// maxFloatDecimals is what [maxDecimals] comes to where the notation states
// no significance: past the first digit of every normal float64.
const maxFloatDecimals = 309

// maxDigits is the most digits [decimalParts] returns, which a buffer for
// them holds without growing. Not a DoS guard: the shortest decimal that
// reads back as a float64 has 17.
const maxDigits = 17

// maxNumberBytes is room for an ordinary formatted number: a buffer of that
// size on the stack grows for a longer one.
const maxNumberBytes = 64

// decimalParts returns the shortest decimal digits that read back as v,
// v positive and finite, written over dst, and the power of ten of the last
// one: v is digits times 10^exp.
func decimalParts(dst []byte, v float64) (digits []byte, exp int) {
	digits = dst[:0]
	var buf [32]byte
	s := strconv.AppendFloat(buf[:0], v, 'e', -1, 64)
	e := bytes.IndexByte(s, 'e') // the exponent AppendFloat wrote, its sign and its digits
	for _, c := range s[:e] {
		if c != '.' {
			digits = append(digits, c)
		}
	}
	exp = decimalInt(string(s[e+2:]))
	if s[e+1] == '-' {
		exp = -exp
	}
	return digits, exp - (len(digits) - 1)
}

// appendFloat appends v times 10^shift, a value a float64 need not hold, in
// the notation f with dec decimals (maxDecimals for the notation's own),
// trailing decimal zeros erased when erase is set, as LibreOffice's
// doubleToString does: the shortest representation of v, rounded half up to
// at most 15 significant digits, an integer below 2^53 written whole in fixed
// and automatic notation.
func appendFloat(b []byte, v float64, shift int, f floatFormat, dec int, erase bool) []byte {
	if math.IsNaN(v) {
		return append(b, "NaN"...)
	}
	if math.Signbit(v) {
		b, v = append(b, '-'), -v
	}
	if math.IsInf(v, 0) {
		return append(b, "INF"...)
	}
	var buf [maxDigits]byte
	digits, pexp := append(buf[:0], '0'), 0
	if v != 0 {
		digits, pexp = decimalParts(buf[:0], v)
	}
	return appendDecimal(b, digits, pexp+shift, v < 0x1p53, f, dec, erase)
}

// appendDecimal is [appendFloat] for the digits of a value, at most
// [maxDigits], and the power of ten of the last one; small reports a value
// under 2^53. It rounds digits in place.
func appendDecimal(b []byte, digits []byte, pexp int, small bool, f floatFormat, dec int, erase bool) []byte {
	origDigits := len(digits)
	nExp := origDigits + pexp - 1
	roundDigits := 15
	if (f == fmtAuto || f == fmtF) && pexp >= 0 && small {
		f = fmtF
		if dec == maxDecimals {
			dec = 0
		} else {
			dec = max(-15, min(dec, 15))
		}
		if erase && dec > 0 {
			dec = 0
		}
		roundDigits = origDigits
	}
	if f == fmtAuto {
		if nExp <= -15 || nExp >= 15 {
			if dec == maxDecimals {
				dec = 14
			}
			f = fmtE
		} else {
			if dec == maxDecimals {
				if nExp < 14 {
					dec = 15 - nExp - 1
				} else {
					dec = 15
				}
			}
			f = fmtF
		}
	}
	if dec == maxDecimals {
		dec = maxFloatDecimals
	}
	nDigits := dec + 1
	if f == fmtF {
		nDigits += nExp
	}
	roundDigits = min(nDigits, roundDigits)
	if nDigits >= 0 && origDigits > roundDigits {
		// Round half up at roundDigits significant digits.
		up := digits[roundDigits] >= '5'
		for i := roundDigits; i < origDigits; i++ {
			digits[i] = '0'
		}
		if up {
			i := roundDigits - 1
			for ; i >= 0; i-- {
				if digits[i] == '9' {
					digits[i] = '0'
					continue
				}
				digits[i]++
				break
			}
			if i < 0 {
				// Every digit is 0 now.
				digits[0] = '1'
				nExp++
				if f == fmtF {
					nDigits++
				}
			}
		}
	}
	if erase {
		// The zeros after the last digit and the point are not written.
		keep := len(digits)
		if f == fmtF {
			keep = max(keep, nExp+1)
		}
		nDigits = min(nDigits, keep)
	}
	start := len(b)
	hasDec := false
	decPos := 1
	if f == fmtF {
		if nExp < 0 {
			b = append(b, '0')
			if dec > 0 {
				b = append(b, '.')
				hasDec = true
			}
			n := -nExp - 1
			if nDigits <= 0 {
				n = dec
			}
			b = appendZeros(b, n)
			decPos = 0
		} else {
			decPos = nExp + 1
		}
	}
	if nDigits > 0 {
		for i := 0; ; i++ {
			c := byte('0')
			if i < len(digits) {
				c = digits[i]
			}
			b = append(b, c)
			nDigits--
			if nDigits == 0 {
				break
			}
			if decPos > 0 {
				decPos--
				if decPos == 0 {
					b = append(b, '.')
					hasDec = true
				}
			}
		}
	}
	if !hasDec && f == fmtF {
		b = appendZeros(b, decPos-1)
	}
	if erase && hasDec {
		n := len(b)
		for n > start && b[n-1] == '0' {
			n--
		}
		if n > start && b[n-1] == '.' {
			n--
		}
		b = b[:n]
	}
	if f == fmtE || f == fmtE2 {
		if len(b) == start {
			b = append(b, '1')
		}
		sign := byte('+')
		if nExp < 0 {
			nExp, sign = -nExp, '-'
		}
		b = append(b, 'E', sign)
		if f == fmtE || nExp >= 100 {
			b = append(b, byte('0'+nExp/100%10))
		}
		b = append(b, byte('0'+nExp/10%10), byte('0'+nExp%10))
	}
	return b
}

// appendZeros appends n zeros, none for a negative n.
func appendZeros(b []byte, n int) []byte {
	for range n {
		b = append(b, '0')
	}
	return b
}

// significant15 returns x rounded half up to 15 significant digits, from
// the shortest decimal that reads back as x: the value Excel and Calc
// show in a section of digit placeholders without an exponent, the float
// noise past the 15th digit gone before the format rounds to its own
// decimals, so 1197858.2014999967 shows .202 in a format of three
// decimals. Excel rounds a scientific mantissa from the rounded value
// too, Calc from the value as it is. Calc narrows a General number to
// its column from the value as it is; Excel narrows General from the
// rounded value ([excelNarrow]).
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx v2FxTestFiles/spreadsheet/Connection.xlsx: Excel
//     prints 1197858.2014999967 and 1186494.8504999997 in General, in a
//     column of 15 characters, as 1197858.202 and 1186494.851.
//   - poi/xlsx spreadsheet/AverageTaxRates.xlsx: Excel prints
//     0.17849999999999999 and 0.34449999999999997 in 0.0% as 17.9% and
//     34.5%, from the hundredfold values 17.849999999999998 and
//     34.449999999999996.
//   - libreoffice/ods sc/tdf129410.ods: LibreOffice prints a formula's
//     2026.5, which litho computes as 2026.5 less float noise, in a
//     format of no decimals as 2027.
//   - probe, ods: LibreOffice prints 1197858.2014999967 and its negative
//     in 0.000 as 1197858.202 and -1197858.202,
//     0.000014999999999999998 in 0.00000 as 0.00002, 0.0595 in 0.0% as
//     6.0%, 2026.4999999999998 in 0 as 2027, and 123499.99999999999 in
//     0.00E+00 as 1.23E+05; in General, in a column of 11 characters,
//     1197858.2014999967 as 1197858.201, and in one of 10,
//     1186494.8504999997 as 1186494.85.
//   - probe, xlsx: Excel prints 123499.99999999999 in 0.00E+00 as
//     1.24E+05, 0.49999999999999994 in 0 as 1, and 1e15+0.5 in General
//     as 1E+15.
func significant15(x float64) float64 {
	if x == 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	var buf [maxDigits]byte
	r, _, _ := significantParts(buf[:0], math.Abs(x))
	return math.Copysign(r, x)
}

// significantParts returns [significant15] of x, positive and finite, with
// its digits written over dst and the power of ten of the last one, as
// [decimalParts] returns them.
func significantParts(dst []byte, x float64) (r float64, digits []byte, exp int) {
	digits, exp = decimalParts(dst, x)
	if len(digits) <= 15 {
		return x, digits, exp
	}
	up := digits[15] >= '5'
	exp += len(digits) - 15
	digits = digits[:15]
	if up {
		i := 14
		for ; i >= 0 && digits[i] == '9'; i-- {
			digits[i] = '0'
		}
		if i < 0 {
			digits = append(digits[:0], '1')
			exp += 15
		} else {
			digits[i]++
		}
	}
	var buf [32]byte
	s := append(append(buf[:0], digits...), 'e')
	r, err := strconv.ParseFloat(string(strconv.AppendInt(s, int64(exp), 10)), 64)
	if err != nil {
		// Out of range past the largest double: the value stands.
		r = x
	}
	digits, exp = decimalParts(dst, r)
	return r, digits, exp
}
