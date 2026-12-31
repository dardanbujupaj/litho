package ooxml

import "github.com/gotenberg/litho/pkg/internal/css"

// rampColor returns Office's colour at t in [0, 1] along the run from a to b.
func rampColor(a, b RampStop, t float64) css.Color {
	r := newRampBlend(a, b)
	return r.color(t)
}
