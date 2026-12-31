package typeset

import "slices"

// Kappa is where a cubic Bézier curve that draws a quarter of a circle has
// its control points: at this share of the radius from its ends, along the
// tangents.
const Kappa = 0.5522847498

// RectOps returns the closed path of the rectangle r, from its top-left
// corner, clockwise on the page.
func RectOps(r Rect) []PathOp {
	return []PathOp{
		{Kind: MoveTo, P: [3]Point{{X: r.X, Y: r.Y}}},
		{Kind: LineTo, P: [3]Point{{X: r.X + r.Width, Y: r.Y}}},
		{Kind: LineTo, P: [3]Point{{X: r.X + r.Width, Y: r.Y + r.Height}}},
		{Kind: LineTo, P: [3]Point{{X: r.X, Y: r.Y + r.Height}}},
		{Kind: ClosePath},
	}
}

// LineOps returns the open path of the segment from (x1, y1) to (x2, y2).
func LineOps(x1, y1, x2, y2 float64) []PathOp {
	return []PathOp{
		{Kind: MoveTo, P: [3]Point{{X: x1, Y: y1}}},
		{Kind: LineTo, P: [3]Point{{X: x2, Y: y2}}},
	}
}

// EllipseOps returns the closed path of the ellipse of center (cx, cy) and
// radii rx and ry, in four cubic Bézier curves, from its rightmost point,
// clockwise on the page.
func EllipseOps(cx, cy, rx, ry float64) []PathOp {
	kx, ky := float64(rx*Kappa), float64(ry*Kappa)
	return []PathOp{
		{Kind: MoveTo, P: [3]Point{{X: cx + rx, Y: cy}}},
		{Kind: CurveTo, P: [3]Point{{X: cx + rx, Y: cy + ky}, {X: cx + kx, Y: cy + ry}, {X: cx, Y: cy + ry}}},
		{Kind: CurveTo, P: [3]Point{{X: cx - kx, Y: cy + ry}, {X: cx - rx, Y: cy + ky}, {X: cx - rx, Y: cy}}},
		{Kind: CurveTo, P: [3]Point{{X: cx - rx, Y: cy - ky}, {X: cx - kx, Y: cy - ry}, {X: cx, Y: cy - ry}}},
		{Kind: CurveTo, P: [3]Point{{X: cx + kx, Y: cy - ry}, {X: cx + rx, Y: cy - ky}, {X: cx + rx, Y: cy}}},
		{Kind: ClosePath},
	}
}

// MapOps returns ops mapped by m: a new slice, or ops itself under the
// identity.
func MapOps(ops []PathOp, m Matrix) []PathOp {
	if m == Identity {
		return slices.Clip(ops)
	}
	out := make([]PathOp, len(ops))
	for i, op := range ops {
		out[i].Kind = op.Kind
		for j, p := range op.P {
			out[i].P[j] = m.Apply(p)
		}
	}
	return out
}

// CubicAt returns the point at the parameter t of the cubic Bézier curve p0
// to p3.
func CubicAt(p0, p1, p2, p3 Point, t float64) Point {
	s := 1 - t
	a, b, c, d := float64(s*s)*s, float64(3*s*s)*t, float64(3*s*t)*t, float64(t*t)*t
	return Point{
		X: float64(a*p0.X) + float64(b*p1.X) + float64(c*p2.X) + float64(d*p3.X),
		Y: float64(a*p0.Y) + float64(b*p1.Y) + float64(c*p2.Y) + float64(d*p3.Y),
	}
}
