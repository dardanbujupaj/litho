package sheet

import (
	"strconv"
)

// strconvFloat writes v with four decimals.
func strconvFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', 4, 64)
}

// ordered reports a <= b: false when either is NaN.
func ordered(a, b float64) bool { return a <= b }
