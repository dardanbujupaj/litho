package shape

import (
	"fmt"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// framePolygons returns the subpaths of ops as polygons, their curves cut into
// chords.
func framePolygons(ops []typeset.PathOp) [][]typeset.Point {
	var out [][]typeset.Point
	var cur []typeset.Point
	for _, op := range ops {
		switch op.Kind {
		case typeset.MoveTo, typeset.LineTo:
			cur = append(cur, op.P[0])
		case typeset.CurveTo:
			a := cur[len(cur)-1]
			const n = 64
			for i := 1; i <= n; i++ {
				t := float64(i) / n
				u := 1 - t
				at := func(p0, p1, p2, p3 float64) float64 {
					return u*u*u*p0 + 3*u*u*t*p1 + 3*u*t*t*p2 + t*t*t*p3
				}
				cur = append(cur, typeset.Point{X: at(a.X, op.P[0].X, op.P[1].X, op.P[2].X), Y: at(a.Y, op.P[0].Y, op.P[1].Y, op.P[2].Y)})
			}
		case typeset.ClosePath:
			out = append(out, cur)
			cur = nil
		}
	}
	return out
}

// area returns the sum of the signed areas of polys, positive clockwise on
// a page whose y grows downwards.
func area(polys [][]typeset.Point) float64 {
	var sum float64
	for _, p := range polys {
		for i, a := range p {
			b := p[(i+1)%len(p)]
			sum += (a.X*b.Y - b.X*a.Y) / 2
		}
	}
	return sum
}

// TestFrame_CoversTheSides checks every choice of sides of sharp and
// rounded frames: the sides on and the sides off fill the whole frame
// between them, and sharp sides cover their trapezoids.
func TestFrame_CoversTheSides(t *testing.T) {
	t.Parallel()
	outer := typeset.Rect{X: 10, Y: 20, Width: 100, Height: 60}
	for _, widths := range [][4]float64{{4, 4, 4, 4}, {1, 7, 3, 12}, {0, 2, 5, 0}, {0, 0, 0, 3}} {
		inner := typeset.Rect{X: outer.X + widths[3], Y: outer.Y + widths[0], Width: outer.Width - widths[1] - widths[3], Height: outer.Height - widths[0] - widths[2]}
		for _, radius := range []float64{0, 2, 15} {
			o, in := FrameEdge{Rect: outer}, FrameEdge{Rect: inner}
			for c := range 4 {
				o.Radii[c] = [2]float64{radius, radius}
				// The sides beside corner c: the left or right one, and
				// the top or bottom one.
				h, v := widths[3], widths[0]
				if c == 1 || c == 2 {
					h = widths[1]
				}
				if c >= 2 {
					v = widths[2]
				}
				if x, y := radius-h, radius-v; x > 0 && y > 0 {
					in.Radii[c] = [2]float64{x, y}
				}
			}
			whole := outer.Width*outer.Height - inner.Width*inner.Height
			if radius > 0 {
				// A corner of radii a, b cuts (1-pi/4)ab from its rectangle.
				const cut = 1 - math.Pi/4
				for c := range 4 {
					whole -= cut * (o.Radii[c][0]*o.Radii[c][1] - in.Radii[c][0]*in.Radii[c][1])
				}
			}
			for bits := 1; bits < 15; bits++ {
				var on, off [4]bool
				var want float64
				for s := range 4 {
					on[s] = bits&(1<<s) != 0
					off[s] = !on[s]
					long, short := outer.Width, inner.Width
					if s%2 == 1 {
						long, short = outer.Height, inner.Height
					}
					if on[s] {
						want += widths[s] * (long + short) / 2
					}
				}
				name := fmt.Sprintf("widths %v radius %v sides %v", widths, radius, on)
				a := area(framePolygons(Frame(o, in, widths, on)))
				b := area(framePolygons(Frame(o, in, widths, off)))
				// The cubics overshoot their ellipses by a few ten-thousandths.
				if math.Abs(a+b-whole) > 2e-4*whole {
					t.Errorf("%s: the sides cover %.3f and the others %.3f, want %.3f together", name, a, b, whole)
				}
				if radius == 0 && math.Abs(a-want) > 1e-9 {
					t.Errorf("%s: area %v, want %v", name, a, want)
				}
			}
		}
	}
}

// TestFrame_Runs checks the number of subpaths, one per run of sides that
// meet, and that a sharp side alone is a rectangle of four corners.
func TestFrame_Runs(t *testing.T) {
	t.Parallel()
	o := FrameEdge{Rect: typeset.Rect{Width: 100, Height: 50}}
	tests := []struct {
		name          string
		widths        [4]float64
		on            [4]bool
		runs, corners int
	}{
		{"bottom alone", [4]float64{0, 0, 1, 0}, [4]bool{false, false, true, false}, 1, 4},
		{"left alone", [4]float64{0, 0, 0, 1}, [4]bool{false, false, false, true}, 1, 4},
		{"left and top", [4]float64{1, 0, 0, 1}, [4]bool{true, false, false, true}, 1, 6},
		{"all but the bottom", [4]float64{1, 1, 0, 1}, [4]bool{true, true, false, true}, 1, 8},
		{"top and bottom", [4]float64{1, 0, 1, 0}, [4]bool{true, false, true, false}, 2, 8},
		{"none", [4]float64{}, [4]bool{}, 0, 0},
		{"all", [4]float64{1, 1, 1, 1}, [4]bool{true, true, true, true}, 0, 0},
	}
	for _, tt := range tests {
		in := FrameEdge{Rect: typeset.Rect{X: tt.widths[3], Y: tt.widths[0], Width: 100 - tt.widths[1] - tt.widths[3], Height: 50 - tt.widths[0] - tt.widths[2]}}
		polys := framePolygons(Frame(o, in, tt.widths, tt.on))
		corners := 0
		for _, p := range polys {
			corners += len(p)
		}
		if len(polys) != tt.runs || corners != tt.corners {
			t.Errorf("%s: %d subpaths of %d corners, want %d of %d", tt.name, len(polys), corners, tt.runs, tt.corners)
		}
	}
}
