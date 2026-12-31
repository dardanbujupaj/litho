package typeset

import (
	"math"
	"slices"
	"testing"
)

func TestRectOps(t *testing.T) {
	t.Parallel()

	want := []PathOp{
		{Kind: MoveTo, P: [3]Point{{X: 1, Y: 2}}},
		{Kind: LineTo, P: [3]Point{{X: 4, Y: 2}}},
		{Kind: LineTo, P: [3]Point{{X: 4, Y: 6}}},
		{Kind: LineTo, P: [3]Point{{X: 1, Y: 6}}},
		{Kind: ClosePath},
	}
	if got := RectOps(Rect{X: 1, Y: 2, Width: 3, Height: 4}); !slices.Equal(got, want) {
		t.Errorf("RectOps = %v, want %v", got, want)
	}
}

func TestLineOps(t *testing.T) {
	t.Parallel()

	want := []PathOp{{Kind: MoveTo, P: [3]Point{{X: 1, Y: 2}}}, {Kind: LineTo, P: [3]Point{{X: 3, Y: 4}}}}
	if got := LineOps(1, 2, 3, 4); !slices.Equal(got, want) {
		t.Errorf("LineOps = %v, want %v", got, want)
	}
}

// TestEllipseOps checks that the points of each curve lie on the ellipse,
// to the accuracy of four cubic curves, and that the path closes.
func TestEllipseOps(t *testing.T) {
	t.Parallel()

	ops := EllipseOps(10, 20, 4, 2)
	if len(ops) != 6 || ops[0].Kind != MoveTo || ops[5].Kind != ClosePath {
		t.Fatalf("EllipseOps = %v", ops)
	}
	start := ops[0].P[0]
	from := start
	for _, op := range ops[1:5] {
		for _, at := range []float64{0, 0.25, 0.5, 0.75, 1} {
			p := CubicAt(from, op.P[0], op.P[1], op.P[2], at)
			if r := math.Hypot((p.X-10)/4, (p.Y-20)/2); math.Abs(r-1) > 3e-4 {
				t.Errorf("%v is at %v radii of the center", p, r)
			}
		}
		from = op.P[op.Kind.Points()-1]
	}
	if from != start {
		t.Errorf("the curves end at %v, want %v", from, start)
	}
}

func TestMapOps(t *testing.T) {
	t.Parallel()

	ops := LineOps(1, 2, 3, 4)
	got := MapOps(ops, Matrix{A: 2, D: 3, E: 10})
	if got[0].P[0] != (Point{X: 12, Y: 6}) || got[1].P[0] != (Point{X: 16, Y: 12}) {
		t.Errorf("MapOps = %v", got)
	}
	if ops[0].P[0] != (Point{X: 1, Y: 2}) {
		t.Errorf("the operators mapped changed: %v", ops)
	}
	if got := MapOps(ops, Identity); !slices.Equal(got, ops) || cap(got) != len(got) {
		t.Errorf("the identity gives %v of capacity %d", got, cap(got))
	}
}

func TestOpKind_Points(t *testing.T) {
	t.Parallel()

	for k, want := range map[OpKind]int{MoveTo: 1, LineTo: 1, CurveTo: 3, ClosePath: 0} {
		if got := k.Points(); got != want {
			t.Errorf("operator %d uses %d points, want %d", k, got, want)
		}
	}
}
