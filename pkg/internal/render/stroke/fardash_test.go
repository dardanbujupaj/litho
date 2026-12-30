package stroke

import (
	"math"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// TestStreamDashesFarFromTheStart reads lines so long that a float64 near the
// raster no longer tells one dash from the next: the read ends, and the line
// shows, solid where its dashes have no place.
func TestStreamDashesFarFromTheStart(t *testing.T) {
	t.Parallel()
	across := func(far float64) []geom.Point { return []geom.Point{pt(-far, 45), pt(far, 45)} }
	for name, c := range map[string]struct {
		dash    []float64
		phase   float64
		line    []geom.Point
		painted float64
	}{
		"dashes told apart":                   {[]float64{8, 8}, 0, across(1e9), 64},
		"dashes below the spacing":            {[]float64{8, 8}, 0, across(1e18), 120},
		"many elements":                       {[]float64{3, 0, 8, 1, 2, 5, 0, 0}, 0, across(1e19), 120},
		"past any raster":                     {[]float64{8, 8}, 0, across(1e300), 120},
		"after a long line":                   {[]float64{1e-9, 1e-9}, 0, []geom.Point{pt(1e18, 900), pt(0, 900), pt(0, 45), pt(120, 45)}, 120},
		"an odd array whose double overflows": {[]float64{1e308}, -1, across(1e9), 120},
	} {
		var p geom.Path
		p.MoveTo(c.line[0])
		for _, q := range c.line[1:] {
			p.LineTo(q)
		}
		st, err := NewStream(t.Context(), p, Style{Width: 2, Dash: c.dash, DashPhase: c.phase}, geom.Identity, 0.1, geom.Rect{Max: pt(streamW, streamH)})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		done, painted := make(chan error, 1), 0.0
		go func() {
			done <- st.Read(t.Context(), geom.Rect{Max: pt(streamW, streamH)}, func(contour []geom.Point) {
				lo, hi := pt(math.Inf(1), math.Inf(1)), pt(math.Inf(-1), math.Inf(-1))
				for _, q := range contour {
					lo, hi = pt(min(lo.X, q.X), min(lo.Y, q.Y)), pt(max(hi.X, q.X), max(hi.Y, q.Y))
				}
				if hi.Y-lo.Y == 2 { // along the row
					painted += max(min(hi.X, streamW)-max(lo.X, 0), 0)
				}
			})
		}()
		select {
		case err = <-done:
		case <-time.After(30 * time.Second):
			t.Fatalf("%s: still at work", name)
		}
		if err != nil || math.Abs(painted-c.painted) > 1e-3 {
			t.Errorf("%s: %g of %d pixels painted, want %g; %v", name, painted, streamW, c.painted, err)
		}
	}
}
