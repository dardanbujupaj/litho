// Package matrix turns the computed transform functions of package css
// into matrices, and projects 3D ones onto the page (CSS Transforms 1 and
// 2): for the boxes of the HTML layout and the elements of an SVG drawing
// alike.
package matrix

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// maxLength bounds every number of a matrix, a length in points: a larger one
// acts as this one. Overflow guard, not spec-mandated: 2^20 points, 370
// metres, is beyond any page.
const maxLength = 1 << 20

// clamp bounds v to [maxLength], and makes what is no number 0.
func clamp(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return min(max(v, -maxLength), maxLength)
}

// Matrix3D is a 4x4 matrix, row by row, for column vectors.
type Matrix3D [16]float64

// Identity3D is the identity.
var Identity3D = Matrix3D{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}

// Mul returns a·b: b applied first.
func Mul(a, b Matrix3D) Matrix3D {
	var out Matrix3D
	for r := range 4 {
		for c := range 4 {
			var s float64
			for k := range 4 {
				s += float64(a[r*4+k] * b[k*4+c])
			}
			out[r*4+c] = s
		}
	}
	return out
}

// Translate returns the translation by (x, y, z).
func Translate(x, y, z float64) Matrix3D {
	m := Identity3D
	m[3], m[7], m[11] = x, y, z
	return m
}

// Of2D returns the 4x4 matrix of the 2D matrix m.
func Of2D(m typeset.Matrix) Matrix3D {
	return Matrix3D{m.A, m.C, 0, m.E, m.B, m.D, 0, m.F, 0, 0, 1, 0, 0, 0, 0, 1}
}

// Is3D reports a transform function no 2D matrix gives.
func Is3D(f css.TransformFunc) bool {
	return f.Kind == css.TransformMatrix3D || f.Kind == css.TransformPerspective || f.Kind == css.TransformTranslate && f.V[0] != 0
}

// Function3D returns the 4x4 matrix of one transform function on the
// reference box r (CSS Transforms 2, 12).
func Function3D(f css.TransformFunc, r typeset.Rect) Matrix3D {
	switch f.Kind { //nolint:exhaustive // the 2D functions go through Function
	case css.TransformMatrix3D:
		if f.M == nil {
			return Identity3D
		}
		m := Matrix3D(*f.M)
		for i := range m {
			m[i] = clamp(m[i])
		}
		return m
	case css.TransformPerspective:
		m := Identity3D
		if d := clamp(f.V[0]); d > 0 {
			m[14] = -1 / d
		}
		return m
	case css.TransformTranslate:
		m := Of2D(Function(f, r))
		m[11] = clamp(f.V[0])
		return m
	}
	return Of2D(Function(f, r))
}

// Function returns the matrix of one transform function on a border box
// r (CSS Transforms 1, 13.1).
func Function(f css.TransformFunc, r typeset.Rect) typeset.Matrix {
	v := f.V
	for i := range v {
		v[i] = clamp(v[i])
	}
	switch f.Kind { //nolint:exhaustive // the 3D functions go through Function3D
	case css.TransformMatrix:
		return typeset.Matrix{A: v[0], B: v[1], C: v[2], D: v[3], E: v[4], F: v[5]}
	case css.TransformTranslate:
		return typeset.Matrix{A: 1, D: 1, E: f.X.Resolve(r.Width), F: f.Y.Resolve(r.Height)}
	case css.TransformScale:
		return typeset.Matrix{A: v[0], D: v[1]}
	case css.TransformRotate:
		sin, cos := detmath.Sincos(v[0])
		return typeset.Matrix{A: cos, B: sin, C: -sin, D: cos}
	case css.TransformSkew:
		return typeset.Matrix{A: 1, B: detmath.Tan(v[1]), C: detmath.Tan(v[0]), D: 1}
	}
	return typeset.Identity
}

// Project returns the 2D matrix that draws the plane z = 0 of the 3D
// matrix m on the page, for the box r, and false when the box is not
// drawn: a corner at or behind the eye, or a projection of no area.
func Project(m Matrix3D, r typeset.Rect) (typeset.Matrix, bool) {
	corners := [4][2]float64{{r.X, r.Y}, {r.X + r.Width, r.Y}, {r.X, r.Y + r.Height}, {r.X + r.Width, r.Y + r.Height}}
	var out [4][2]float64
	for i, c := range corners {
		w := float64(m[12]*c[0]) + float64(m[13]*c[1]) + m[15]
		if !(w > 0) {
			return typeset.Identity, false
		}
		out[i] = [2]float64{
			(float64(m[0]*c[0]) + float64(m[1]*c[1]) + m[3]) / w,
			(float64(m[4]*c[0]) + float64(m[5]*c[1]) + m[7]) / w,
		}
	}
	if m[12] == 0 && m[13] == 0 {
		w := m[15]
		return typeset.Matrix{A: m[0] / w, B: m[4] / w, C: m[1] / w, D: m[5] / w, E: m[3] / w, F: m[7] / w}, true
	}
	return fitCorners(corners, out)
}

// fitCorners returns the 2D matrix that maps the corners from closest to
// the points to, by least squares, and false for a degenerate box.
func fitCorners(from, to [4][2]float64) (typeset.Matrix, bool) {
	// The normal equations of x' = a x + c y + e (and of y' alike) over
	// the four corners, solved by Cramer's rule.
	var sxx, sxy, syy, sx, sy float64
	var tx, ty [3]float64
	for i, p := range from {
		x, y := p[0], p[1]
		sxx += float64(x * x)
		sxy += float64(x * y)
		syy += float64(y * y)
		sx += x
		sy += y
		for k, v := range [2]float64{to[i][0], to[i][1]} {
			t := &tx
			if k == 1 {
				t = &ty
			}
			t[0] += float64(v * x)
			t[1] += float64(v * y)
			t[2] += v
		}
	}
	det3 := func(a, b, c [3]float64) float64 {
		return float64(a[0]*(float64(b[1]*c[2])-float64(b[2]*c[1]))) -
			float64(a[1]*(float64(b[0]*c[2])-float64(b[2]*c[0]))) +
			float64(a[2]*(float64(b[0]*c[1])-float64(b[1]*c[0])))
	}
	r0, r1, r2 := [3]float64{sxx, sxy, sx}, [3]float64{sxy, syy, sy}, [3]float64{sx, sy, 4}
	d := det3(r0, r1, r2)
	if math.Abs(d) < 1e-12 {
		return typeset.Identity, false
	}
	solve := func(t [3]float64) [3]float64 {
		c0, c1, c2 := [3]float64{r0[0], r1[0], r2[0]}, [3]float64{r0[1], r1[1], r2[1]}, [3]float64{r0[2], r1[2], r2[2]}
		cols := func(a, b, c [3]float64) float64 {
			return det3([3]float64{a[0], b[0], c[0]}, [3]float64{a[1], b[1], c[1]}, [3]float64{a[2], b[2], c[2]})
		}
		return [3]float64{cols(t, c1, c2) / d, cols(c0, t, c2) / d, cols(c0, c1, t) / d}
	}
	x, y := solve(tx), solve(ty)
	return typeset.Matrix{A: x[0], C: x[1], E: x[2], B: y[0], D: y[1], F: y[2]}, true
}
