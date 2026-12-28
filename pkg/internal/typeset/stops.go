package typeset

// StopColor returns the colour the stop list stops, in order of offset and
// not empty, reaches at offset at.
func StopColor(stops []ColorStop, at float64) Color {
	for i := 1; i < len(stops); i++ {
		a, b := stops[i-1], stops[i]
		if b.Offset >= at {
			t := at
			if b.Offset > a.Offset {
				t = (at - a.Offset) / (b.Offset - a.Offset)
			}
			t = min(max(t, 0), 1)
			return Color{
				R: a.Color.R + float64(t*(b.Color.R-a.Color.R)), G: a.Color.G + float64(t*(b.Color.G-a.Color.G)),
				B: a.Color.B + float64(t*(b.Color.B-a.Color.B)), A: a.Color.A + float64(t*(b.Color.A-a.Color.A)),
			}
		}
	}
	return stops[len(stops)-1].Color
}

// SampleStops returns the colours the stop list stops, in order of offset,
// reaches at n offsets evenly apart, two at least: a gradient of more stops
// than a caller draws, drawn with n of its colours.
func SampleStops(stops []ColorStop, n int) []ColorStop {
	out := make([]ColorStop, n)
	for i := range out {
		at := float64(i) / float64(n-1)
		for len(stops) > 2 && stops[1].Offset < at {
			stops = stops[1:]
		}
		out[i] = ColorStop{Offset: at, Color: StopColor(stops, at)}
	}
	return out
}
