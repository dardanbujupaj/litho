package sheet

import (
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// strconvFloat writes v with four decimals.
func strconvFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', 4, 64)
}

// ordered reports a <= b: false when either is NaN.
func ordered(a, b float64) bool { return a <= b }

// colorOf returns c as a composition colour.
func colorOf(c css.Color) typeset.Color {
	return typeset.Color{R: c.R, G: c.G, B: c.B, A: c.A}
}
