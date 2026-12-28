package sheet

import (
	"math"
	"strconv"
	"strings"
)

// numberBase is a base the functions of ECMA-376 Part 1, 18.17.7 (BIN2DEC to
// OCT2HEX) and ODF 1.3 Part 4, 6.19 read and write a whole number in, by its
// name there: at most ten digits, the first half of those numbers positive and
// the others standing for the negative ones, 2 to the power bits less.
type numberBase struct {
	base, bits int
}

// numberBases are the bases by name.
var numberBases = map[string]numberBase{"BIN": {2, 10}, "OCT": {8, 30}, "HEX": {16, 40}}

// baseFunctionOf returns the function that turns a number of one base into
// another fn names, "HEX2DEC", one without compute for another name.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/57196.xlsx, saved by Excel, holds the results of 31
//     calls of HEX2DEC.
//   - probe, xlsx: LibreOffice 26.8.3.1 computes -2 for HEX2DEC("FFFFFFFFFE"),
//     FFFFFFFFFF for DEC2HEX(-1,2), an error for DEC2HEX(255,1) and
//     DEC2BIN(512), and 1111111101 for DEC2BIN(-3).
func baseFunctionOf(fn string) function {
	from, to, ok := strings.Cut(fn, "2")
	source, read := numberBases[from]
	target, written := numberBases[to]
	if !ok || !read && from != "DEC" || !written && to != "DEC" || from == to {
		return function{}
	}
	most := 2
	if to == "DEC" {
		most = 1
	}
	return function{1, most, func(a *arguments) fval {
		v := a.value(0)
		if v.Kind == Bool {
			if !a.e.doc.ExcelRules {
				a.refused = true
			}
			return a.fail(errValue)
		}
		var n float64
		if read {
			s := strings.TrimSpace(a.text(0))
			if len(s) > 10 {
				return a.fail(errNum)
			}
			if s != "" {
				u, err := strconv.ParseUint(s, source.base, 64)
				if err != nil {
					return a.fail(errNum)
				}
				n = float64(u)
			}
			if n >= float64(int64(1)<<(source.bits-1)) {
				n -= float64(int64(1) << source.bits)
			}
		} else {
			n = a.whole(0, 0)
		}
		if !written {
			return numberValue(n)
		}
		half := float64(int64(1) << (target.bits - 1))
		if n < -half || n >= half {
			return a.fail(errNum)
		}
		if n < 0 {
			// The ten digits a negative number takes leave no room to fill.
			return a.result(strings.ToUpper(strconv.FormatInt(int64(n+float64(2*half)), target.base))) // fits int64: under 2^40
		}
		s := strings.ToUpper(strconv.FormatInt(int64(n), target.base)) // fits int64: under 2^40
		if a.given(1) {
			places := math.Trunc(a.number(1, 0))
			if places < float64(len(s)) || places > 10 {
				return a.fail(errNum)
			}
			s = strings.Repeat("0", int(places)-len(s)) + s // fits int: at most 10
		}
		return a.result(s)
	}}
}
