package slides

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// skewedAboutCentre returns the transform that mirrors, then shears by
// skew degrees, the top edge moving right for a positive angle, then
// turns clockwise by deg degrees, about the center of r (ECMA-376 Part 1,
// 20.1.7.6 xfrm: the flips apply before the rotation; ODF 1.3 Part 3,
// 19.228 draw:transform, whose skewX applies before its rotate).
func skewedAboutCentre(r typeset.Rect, deg, skew float64, flipH, flipV bool) typeset.Matrix {
	deg = math.Mod(deg, 360)
	if math.IsNaN(deg) {
		deg = 0
	}
	if math.IsNaN(skew) || math.Abs(skew) > maxSkew {
		skew = 0
	}
	if deg == 0 && skew == 0 && !flipH && !flipV {
		return typeset.Identity
	}
	cx, cy := r.X+float64(r.Width/2), r.Y+float64(r.Height/2)
	f := typeset.Identity
	if flipH {
		f.A = -1
	}
	if flipV {
		f.D = -1
	}
	// With y down, a point above the center has a negative y: the shear
	// moves it right for a positive angle.
	sh := typeset.Matrix{A: 1, C: -detmath.Tan(skew * math.Pi / 180), D: 1}
	// In page coordinates, y down, a clockwise turn maps the x axis onto
	// (cos, sin).
	s, c := detmath.Sincos(deg * math.Pi / 180)
	rot := typeset.Matrix{A: c, B: s, C: -s, D: c}
	return typeset.Translate(-cx, -cy).Then(f).Then(sh).Then(rot).Then(typeset.Translate(cx, cy))
}

// maxSkew bounds a shear's angle, in degrees: a shear of 90 degrees
// flattens the shape to a line and has no finite matrix.
const maxSkew = 89

// rectOps returns the path of the rectangle r.
func rectOps(r typeset.Rect) []typeset.PathOp {
	pt := func(x, y float64) [3]typeset.Point { return [3]typeset.Point{{X: x, Y: y}} }
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: pt(r.X, r.Y)},
		{Kind: typeset.LineTo, P: pt(r.X+r.Width, r.Y)},
		{Kind: typeset.LineTo, P: pt(r.X+r.Width, r.Y+r.Height)},
		{Kind: typeset.LineTo, P: pt(r.X, r.Y+r.Height)},
		{Kind: typeset.ClosePath},
	}
}

// lineOps returns the path of the segment from (x1, y1) to (x2, y2).
func lineOps(x1, y1, x2, y2 float64) []typeset.PathOp {
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x1, Y: y1}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x2, Y: y2}}},
	}
}

// group wraps frags in a group under m, or returns them as they are under
// the identity.
func group(m typeset.Matrix, frags []typeset.Fragment) []typeset.Fragment {
	if len(frags) == 0 {
		return nil
	}
	if m == typeset.Identity {
		return frags
	}
	return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: frags}}
}

// finite reports whether the position and size of r are finite numbers of
// at most [maxCoordinate] either way, its size not negative.
func finite(r typeset.Rect) bool {
	for _, v := range [4]float64{r.X, r.Y, r.Width, r.Height} {
		if !numeric.Finite(v) || math.Abs(v) > maxCoordinate {
			return false
		}
	}
	return r.Width >= 0 && r.Height >= 0
}

// maxCoordinate bounds the coordinates of a box drawn, in points.
// Anti-DoS guard, not spec-mandated: it keeps the arithmetic finite, and
// holds every coordinate PowerPoint writes, a 32-bit count of EMU.
const maxCoordinate = (1 << 31) / 12700.0
