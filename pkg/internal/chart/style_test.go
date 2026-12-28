package chart

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestSeriesColor_OneAccent locks PowerPoint's colours of four series under a
// chart style of one accent.
func TestSeriesColor_OneAccent(t *testing.T) {
	c := &Chart{Palette: []typeset.Color{rgb(0x9f2936)}, PaletteCycleTint: true}
	for _, tc := range []struct {
		i, n int
		want uint32
	}{{0, 4, 0x7c1e28}, {1, 4, 0x942632}, {2, 4, 0xb16f73}, {3, 4, 0xcfb0b1}, {0, 1, 0x9f2936}} {
		got, w := c.SeriesColor(tc.i, tc.n), rgb(tc.want)
		if d := max(math.Abs(got.R-w.R), math.Abs(got.G-w.G), math.Abs(got.B-w.B)); d > 0.6/255 {
			t.Errorf("series %d of %d is %v, want %06x", tc.i, tc.n, got, tc.want)
		}
	}
}

func TestPoint_FirstOverrideOfAnIndexWins(t *testing.T) {
	first, second := &Paint{Color: red}, &Paint{Color: typeset.Black}
	s := &Series{Points: []Point{{Index: 2, Fill: first}, {Index: 2, Fill: second}}}
	rd := &renderer{ctx: context.Background(), c: &Chart{}}
	if p := rd.point(s, 2); p != &s.Points[0] {
		t.Errorf("point 2 is %+v, want the first override", p)
	}
	if p := rd.point(s, 1); p != nil {
		t.Errorf("point 1 is %+v, want none", p)
	}
	if p := rd.point(s, -1); p != nil {
		t.Errorf("point -1 is %+v, want none", p)
	}
}

func TestRender_EveryPointOverriddenStaysLinear(t *testing.T) {
	// Each plotted point looks its override up several times: a scan of
	// the overrides per lookup takes about 1.5e9 comparisons here, seconds
	// where the indexed lookups take milliseconds.
	vals := make([]float64, manyPoints)
	pts := make([]Point, manyPoints)
	for i := range vals {
		vals[i] = float64(i % 7)
		pts[i] = Point{Index: i, HasMarker: true, Marker: Marker{Symbol: MarkerSquare, Size: 3, Fill: &Paint{Color: red}}}
	}
	c := &Chart{
		Axes: plainAxes(),
		Groups: []*Group{{Kind: Line, XAxis: 0, YAxis: 1, Series: []*Series{
			{Name: "S", Values: Data{Values: nums(vals...), Cached: true}, Points: pts},
		}}},
	}
	fonts := ahem(t)
	done := make(chan []typeset.Fragment, 1)
	go func() { done <- Render(context.Background(), fonts, c, chartRect) }()
	select {
	case frags := <-done:
		if n := len(paths(frags, red)); n != manyPoints {
			t.Errorf("%d markers take their point's fill, want %d", n, manyPoints)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Render does not return within 3 seconds")
	}
}
