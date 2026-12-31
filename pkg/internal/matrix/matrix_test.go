package matrix

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// box is the reference box of the tests.
var box = typeset.Rect{X: 10, Y: 20, Width: 100, Height: 50}

// apply maps the point (x, y) by m.
func apply(m typeset.Matrix, x, y float64) (float64, float64) {
	return m.A*x + m.C*y + m.E, m.B*x + m.D*y + m.F
}

// TestFunction_MapsAPoint checks the matrix of each 2D function and that its
// 3D matrix projects to it, a pixel being three quarters of a point.
func TestFunction_MapsAPoint(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		property, value string
		x, y            float64
	}{
		{"transform", "matrix(1,0,0,1,4,8)", 4, 8},
		{"transform", "translate(50%,-20%)", 51, -8},
		{"transform", "scale(3,-1)", 3, -2},
		{"transform", "rotate(90deg)", -2, 1},
		{"transform", "skewX(45deg)", 3, 2},
	} {
		tr, ok := css.ParseTransform(tt.property, tt.value)
		if !ok {
			t.Fatalf("%s does not parse", tt.value)
		}
		fs := tr.Functions(css.Units{})
		if len(fs) != 1 {
			t.Fatalf("%s: %d functions", tt.value, len(fs))
		}
		flat, ok := Project(Function3D(fs[0], box), box)
		if !ok || Is3D(fs[0]) {
			t.Errorf("%s: taken for a 3D function", tt.value)
		}
		for _, m := range []typeset.Matrix{Function(fs[0], box), flat} {
			if x, y := apply(m, 1, 2); math.Abs(x-tt.x) > 1 || math.Abs(y-tt.y) > 1 {
				t.Errorf("%s maps (1, 2) to (%g, %g), want (%g, %g)", tt.value, x, y, tt.x, tt.y)
			}
		}
	}
}

// TestProject_Perspective checks that a plane moved toward the eye grows, that
// one behind it is not drawn, and that no value makes a matrix that is no
// number.
func TestProject_Perspective(t *testing.T) {
	t.Parallel()
	perspective := css.TransformFunc{Kind: css.TransformPerspective, V: [6]float64{100}}
	near := func(z float64) Matrix3D { return Mul(Function3D(perspective, box), Translate(0, 0, z)) }
	if m, ok := Project(near(50), box); !ok || math.Abs(m.A-2) > 1e-9 {
		t.Errorf("a plane half way to the eye is scaled by %g, want 2", m.A)
	}
	if _, ok := Project(near(100), box); ok {
		t.Error("a plane at the eye is drawn")
	}
	tilted := near(0)
	tilted[12] = 0.001
	if m, ok := Project(tilted, box); !ok || m.A <= 0 || m.A >= 1 {
		t.Errorf("a tilted plane is drawn by %+v, %v", m, ok)
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64} {
		m := Function3D(css.TransformFunc{Kind: css.TransformMatrix3D, M: &[16]float64{v, v, v, v, v, v, v, v, v, v, v, v, v, v, v, v}}, box)
		if p, ok := Project(Mul(m, m), box); ok && math.IsNaN(p.A+p.B+p.C+p.D+p.E+p.F) {
			t.Errorf("a matrix of %g projects to %+v", v, p)
		}
	}
}
