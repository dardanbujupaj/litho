package odf

import (
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// Paint returns the paint that fills a box with the draw:gradient g as
// LibreOffice draws it, its colours alpha opaque:
//
//   - a linear gradient runs along draw:angle from the start colour, which
//     fills the draw:border share of its length first, to the end colour;
//   - an axial one runs from the end colour at both edges, which fills the
//     border, to the start colour in the middle;
//   - a radial one runs along circles from the end colour at draw:cx and
//     draw:cy to the start colour half the box's diagonal away, which
//     fills the border;
//   - an ellipsoid one runs along the ellipses of the box's proportions,
//     the outermost of the size of the one through its corners, with the
//     colours of a radial one.
//
// A square gradient is drawn as a radial one, a rectangular one and an
// ellipsoid one that draw:angle turns as an upright ellipsoid one: near then
// says so, the message of a warning, and is empty otherwise.
//
// # Corpus evidence
//
//   - probe, odt, ods, odp: LibreOffice prints the same circles in the 7 by
//     3.5 cm shape of a radial gradient in the three formats, and ellipses
//     in the one of an ellipsoid gradient.
func (g *Gradient) Paint(alpha float64) (p shape.Paint, near string) {
	stops := g.Stops
	if stops == nil {
		stops = []GradientStop{{Offset: 0, Color: g.Start}, {Offset: 1, Color: g.End}}
	}
	p.Kind = shape.PaintGradient
	b := g.Border
	add := func(at float64, s GradientStop) {
		c := typeset.Color(s.Color.CSS())
		c.A = alpha
		p.Stops = append(p.Stops, typeset.ColorStop{Offset: at, Color: c})
	}
	first, last := stops[0], stops[len(stops)-1]
	switch g.Style {
	case "axial":
		// Half the axis from an edge, the end, to the middle, the start.
		p.Stops = make([]typeset.ColorStop, 0, 2*len(stops)+1)
		p.Angle = axisAngle(g.Angle)
		at := func(s GradientStop) float64 { return float64((b + float64((1-b)*(1-s.Offset))) / 2) }
		if b > 0 {
			add(0, last)
		}
		for _, s := range slices.Backward(stops) {
			add(at(s), s)
		}
		for _, s := range stops[1:] {
			add(1-at(s), s)
		}
		if b > 0 {
			add(1, last)
		}
	case "radial", "ellipsoid", "square", "rectangular":
		p.Stops = make([]typeset.ColorStop, 0, len(stops)+1)
		p.Radial = true
		if p.Circle = g.Style == "radial" || g.Style == "square"; p.Circle {
			dx, dy := g.CX-0.5, g.CY-0.5
			p.Tile = [4]float64{dx, dy, -dx, -dy}
		} else {
			p.Off = [2]float64{2*g.CX - 1, 2*g.CY - 1}
		}
		switch {
		case g.Style == "square":
			near = "square gradients are drawn radial"
		case g.Style == "rectangular":
			near = "rectangular gradients are drawn ellipsoid"
		case g.Style == "ellipsoid" && math.Mod(g.Angle, 180) != 0:
			near = "turned ellipsoid gradients are drawn upright"
		}
		for _, s := range slices.Backward(stops) {
			add((1-b)*(1-s.Offset), s)
		}
		if b > 0 {
			add(1, first)
		}
	default:
		p.Stops = make([]typeset.ColorStop, 0, len(stops)+1)
		p.Angle = axisAngle(g.Angle)
		if g.Style != "linear" {
			near = warn.Shown(g.Style) + " gradients are drawn linear"
		}
		if b > 0 {
			add(0, first)
		}
		for _, s := range stops {
			add(b+float64((1-b)*s.Offset), s)
		}
	}
	return p, near
}

// axisAngle converts a draw:angle, counterclockwise from a gradient running
// top to bottom (ODF 1.3, Part 3, 19.112), into one clockwise from a gradient
// running left to right, in [0, 360).
func axisAngle(a float64) float64 {
	v := math.Mod(90-a, 360)
	if v < 0 {
		v += 360
	}
	return v
}
