package stroke

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/raster"
)

const streamW, streamH = 120, 90

// strokeStream returns the coverage of the stream of a stroke, read strip rows
// at a time.
func strokeStream(t *testing.T, p geom.Path, s Style, m geom.Matrix, strip int) *raster.Coverage {
	t.Helper()
	st, err := NewStream(t.Context(), p, s, m, 0, geom.Rect{Max: pt(streamW, streamH)})
	if err != nil {
		t.Fatal(err)
	}
	out := &raster.Coverage{Width: streamW, Height: streamH, A: make([]float32, streamW*streamH)}
	for y0 := 0; y0 < streamH; y0 += strip {
		y1 := min(y0+strip, streamH)
		part, err := raster.FillStream(t.Context(), raster.Stream{Steps: st.Steps(), Read: func(ctx context.Context, _ geom.Rect, emit func([]geom.Point)) error {
			return st.Read(ctx, geom.Rect{Min: pt(0, float64(y0)), Max: pt(streamW, float64(y1))}, func(c []geom.Point) {
				if c[0] != c[len(c)-1] {
					t.Fatalf("contour from %v to %v is open", c[0], c[len(c)-1])
				}
				emit(c)
			})
		}}, raster.NonZero, streamW, streamH, nil)
		if err != nil {
			t.Fatal(err)
		}
		for y := y0; y < y1; y++ {
			for x := range streamW {
				out.A[y*streamW+x] = part.At(x, y)
			}
		}
	}
	return out
}

func streamPaths() map[string]geom.Path {
	var spiral, waves, mixed geom.Path
	for i := range 400 {
		sin, cos := math.Sincos(float64(i) / 12)
		if q := pt(60+cos*float64(i)/9, 45+sin*float64(i)/9); i == 0 {
			spiral.MoveTo(q)
		} else {
			spiral.LineTo(q)
		}
	}
	waves.MoveTo(pt(-400, 20))
	for i := range 12 {
		x := float64(i)*70 - 400
		waves.CubicTo(pt(x+20, -30), pt(x+50, 120), pt(x+70, 20+float64(i%3)*15))
	}
	mixed.MoveTo(pt(10, 10))
	mixed.LineTo(pt(100, 14))
	mixed.LineTo(pt(100, 14))
	mixed.CubicTo(pt(130, 80), pt(20, 90), pt(20, 40))
	mixed.Close()
	mixed.LineTo(pt(60, 60))
	mixed.MoveTo(pt(50, 30))
	mixed.LineTo(pt(50, 30))
	mixed.MoveTo(pt(5, 85))
	mixed.LineTo(pt(5000, 60))
	return map[string]geom.Path{
		"spiral": spiral, "waves": waves, "mixed": mixed,
		"closed spiral": closedPath(spiral), "square": polyline(true, pt(20, 20), pt(90, 20), pt(90, 70), pt(20, 70)),
	}
}

func closedPath(p geom.Path) geom.Path {
	p.Ops = append(p.Ops[:len(p.Ops):len(p.Ops)], geom.Close)
	return p
}

// TestStreamDrawsTheOutline strokes paths both ways: what the stream draws,
// whole or by strips, is the fill of the outline.
func TestStreamDrawsTheOutline(t *testing.T) {
	t.Parallel()
	styles := []Style{
		{Width: 3, MiterLimit: 10},
		{Width: 8, Cap: SquareCap, Join: BevelJoin},
		{Width: 6, Cap: RoundCap, Join: RoundJoin},
		{},
		{Width: 4, MiterLimit: 10, Dash: []float64{9, 4}, DashPhase: 3},
		{Width: 5, Cap: RoundCap, Join: RoundJoin, Dash: []float64{0, 9}},
		{Width: 5, Cap: SquareCap, MiterLimit: 4, Dash: []float64{7, 11, 3}},
		{Cap: RoundCap, Dash: []float64{5, 5}},
	}
	matrices := map[string]geom.Matrix{
		"plain":  geom.Identity,
		"skewed": {1.1, 0.3, -0.2, -0.7, 5, 80},
	}
	for name, p := range streamPaths() {
		for i, s := range styles {
			for mName, m := range matrices {
				t.Run(fmt.Sprintf("%s/%d/%s", name, i, mName), func(t *testing.T) {
					t.Parallel()
					outline, err := Outline(nil, p, s, m, 0)
					if err != nil {
						t.Fatal(err)
					}
					want, err := raster.Fill(t.Context(), outline, raster.NonZero, streamW, streamH, nil)
					if err != nil {
						t.Fatal(err)
					}
					for _, strip := range []int{streamH, 7} {
						sameCoverage(t, strokeStream(t, p, s, m, strip), want, 0.15, 0.002)
					}
				})
			}
		}
	}
}

// sameCoverage checks that no pixel of got is further than most from want, and
// that they are mean apart at most on average. A pixel two edges cross in depends
// on where its row is cut, and so on the other edges of the row.
func sameCoverage(t *testing.T, got, want *raster.Coverage, most, mean float64) {
	t.Helper()
	sum := 0.0
	for y := range streamH {
		for x := range streamW {
			d := math.Abs(float64(got.At(x, y) - want.At(x, y)))
			if sum += d; d > most {
				t.Errorf("pixel %d,%d = %v, want %v", x, y, got.At(x, y), want.At(x, y))
			}
		}
	}
	if sum /= streamW * streamH; sum > mean {
		t.Errorf("pixels are %v apart on average, want %v at most", sum, mean)
	}
}

// TestStreamBlendsDashes draws lines of far more dashes than pixels: each is as
// dark as its pattern paints, and costs its pixels.
func TestStreamBlendsDashes(t *testing.T) {
	t.Parallel()
	many := make([]float64, 0, 2000)
	for range 1000 {
		many = append(many, 1e-5, 3e-5)
	}
	many[len(many)-1] = 40
	for name, tt := range map[string]struct {
		s     Style
		line  geom.Path
		m     geom.Matrix
		share float64 // of the 10 rows and 120 columns the line crosses
	}{
		"butt":        {Style{Width: 10, Dash: []float64{1e-5, 3e-5}}, polyline(false, pt(-1e6, 45), pt(1e6, 45)), geom.Identity, 0.25},
		"far":         {Style{Width: 10, Dash: []float64{1e-3, 1e-3}}, polyline(false, pt(-1e9, 45), pt(1e9, 45)), geom.Identity, 0.5},
		"filled gaps": {Style{Width: 10, Cap: SquareCap, Dash: []float64{0, 1e-3}}, polyline(false, pt(-10, 45), pt(1e6, 45)), geom.Identity, 1},
		"no ink":      {Style{Width: 10, Dash: []float64{0, 1e-3}}, polyline(false, pt(-10, 45), pt(1e6, 45)), geom.Identity, 0},
		"skewed":      {Style{Width: 10, Dash: []float64{1, 3}}, polyline(false, pt(-1e7, 45), pt(1e7, 45)), geom.Matrix{1e-5, 0, 0, 1, 60, 0}, 0.25},
		"knots":       {Style{Width: 10, Dash: many}, polyline(false, pt(0, 45), pt(1e6, 45)), geom.Identity, 0.01 * 3 / 120},
		"wide":        {Style{Width: 1e7, Cap: RoundCap, Dash: []float64{1e-3, 1e-3}}, polyline(false, pt(-1e8, 45), pt(1e8, 45)), geom.Identity, 9},
	} {
		st, err := NewStream(t.Context(), tt.line, tt.s, tt.m, 0, geom.Rect{Max: pt(streamW, streamH)})
		if err != nil {
			t.Fatal(err)
		}
		contours := 0
		if err := st.Read(t.Context(), geom.Rect{Max: pt(streamW, streamH)}, func([]geom.Point) { contours++ }); err != nil {
			t.Fatal(err)
		}
		if contours > 2*(streamW+streamH) {
			t.Errorf("%s: %d contours for a line of %d pixels", name, contours, streamW)
		}
		got := 0.0
		for _, v := range strokeStream(t, tt.line, tt.s, tt.m, 11).A {
			got += float64(v)
		}
		if got /= 10 * streamW; math.Abs(got-tt.share) > 0.01*max(1, tt.share) {
			t.Errorf("%s: the line paints %v of its band, want %v", name, got, tt.share)
		}
	}
}

func TestStreamStopsWithItsContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	p := polyline(false, pt(0, 0), pt(10, 10))
	st, err := NewStream(ctx, p, Style{Width: 1}, geom.Identity, 0, geom.Rect{Max: pt(streamW, streamH)})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := st.Read(ctx, geom.Rect{Max: pt(streamW, streamH)}, func([]geom.Point) {}); !errors.Is(err, context.Canceled) {
		t.Errorf("Read: err = %v, want context.Canceled", err)
	}
	if _, err := NewStream(ctx, p, Style{Width: 1, Dash: []float64{1}}, geom.Identity, 0, geom.Rect{}); !errors.Is(err, context.Canceled) {
		t.Errorf("NewStream: err = %v, want context.Canceled", err)
	}
}
