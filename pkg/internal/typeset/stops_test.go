package typeset

import (
	"math"
	"slices"
	"testing"
)

// stopList returns n stops evenly apart over [0, 1], each of the color of its
// index.
func stopList(n int, color func(i int) Color) []ColorStop {
	out := make([]ColorStop, n)
	for i := range out {
		out[i] = ColorStop{Offset: float64(i) / float64(n-1), Color: color(i)}
	}
	return out
}

// TestFitStops_DropsStopsThatShowNothing fits long lists whose colors a
// shading's stops hold: every color stays within one level of 8-bit color,
// on both sides of a sharp edge.
func TestFitStops_DropsStopsThatShowNothing(t *testing.T) {
	t.Parallel()
	const n = 5000
	edge := stopList(n, func(i int) Color {
		// Five bands of one color each, met at four edges.
		return Color{R: float64(i / 1000 % 2), B: 1 - float64(i/1000%2), A: 1}
	})
	for i := 1000; i < n; i += 1000 {
		edge[i-1].Offset = edge[i].Offset
	}
	atOne := append(stopList(n, func(i int) Color { return Color{G: float64(i) / n, A: 1} }), ColorStop{Offset: 1, Color: Color{B: 1, A: 1}}, ColorStop{Offset: 1, Color: Color{R: 1, A: 1}})
	for name, tt := range map[string]struct {
		stops []ColorStop
		most  int
	}{
		"short":  {stopList(MaxShadingStops, func(i int) Color { return Color{R: float64(i % 2), A: 1} }), MaxShadingStops},
		"ramp":   {stopList(n, func(i int) Color { return Color{R: float64(i) / n, G: 1 - float64(i)/n, A: 0.5} }), 2},
		"rounds": {stopList(n, func(i int) Color { return Color{R: math.Round(255*float64(i)/n) / 255, A: 1} }), 16},
		"curve":  {stopList(n, func(i int) Color { x := float64(i) / n; return Color{R: x * x, A: 1 - x*x*x} }), 64},
		"bands":  {edge, 10},
		"at one": {atOne, 4},
	} {
		in := append([]ColorStop{}, tt.stops...)
		got, sampled := FitStops(in)
		if sampled || len(got) > tt.most || got[0] != tt.stops[0] || got[len(got)-1] != tt.stops[len(tt.stops)-1] {
			t.Errorf("%s: %d stops, sampled %v, from %v to %v", name, len(got), sampled, got[0], got[len(got)-1])
			continue
		}
		for i, s := range tt.stops {
			if i > 0 && i+1 < len(tt.stops) && tt.stops[i-1].Offset == s.Offset && tt.stops[i+1].Offset == s.Offset {
				continue // between two others at one offset, it shows nowhere
			}
			// At an edge the stops on either side have one offset: the
			// color is one of theirs.
			shown := []Color{StopColor(got, s.Offset)}
			for _, g := range got {
				if g.Offset == s.Offset {
					shown = append(shown, g.Color)
				}
			}
			if !slices.ContainsFunc(shown, func(c Color) bool {
				a, b := c.channels(), s.Color.channels()
				return !slices.ContainsFunc([]int{0, 1, 2, 3}, func(ch int) bool { return math.Abs(a[ch]-b[ch]) > 1.0/255+1e-9 })
			}) {
				t.Fatalf("%s: at %v %v, want %v", name, s.Offset, shown, s.Color)
			}
		}
	}
}

// TestFitStops_SamplesMeans fits a list a shading cannot hold: it says so, keeps
// the ends, and shows the mean of the colors around each place, a transparent
// one weighing nothing.
func TestFitStops_SamplesMeans(t *testing.T) {
	t.Parallel()
	const n = 40001
	for name, tt := range map[string]struct {
		color func(i int) Color
		want  Color
	}{
		"opaque":      {func(i int) Color { return Color{R: float64(i % 2), G: 0.25, A: 1} }, Color{R: 0.5, G: 0.25, A: 1}},
		"transparent": {func(i int) Color { return Color{R: float64(i % 2), A: float64(i % 2)} }, Color{R: 2.0 / 3, A: 0.5}},
	} {
		in := stopList(n, tt.color)
		got, sampled := FitStops(in)
		if !sampled || len(got) != MaxShadingStops || got[0] != in[0] || got[len(got)-1] != in[n-1] {
			t.Fatalf("%s: %d stops, sampled %v", name, len(got), sampled)
		}
		for i, s := range got[1 : len(got)-1] {
			if !(s.Offset > got[i].Offset) {
				t.Fatalf("%s: stop %d at %v after %v", name, i+1, s.Offset, got[i].Offset)
			}
			a, b := s.Color.channels(), tt.want.channels()
			for ch := range a {
				if math.Abs(a[ch]-b[ch]) > 0.02 {
					t.Fatalf("%s: at %v %v, want %v", name, s.Offset, s.Color, tt.want)
				}
			}
		}
	}
}

func BenchmarkFitStops(b *testing.B) {
	in := stopList(100000, func(i int) Color { return Color{R: float64(i % 2), A: 1} })
	b.ReportAllocs()
	for b.Loop() {
		FitStops(in)
	}
}
