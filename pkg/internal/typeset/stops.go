package typeset

import "math"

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

// FitStops returns the gradient of the stop list stops, in order of offset,
// in the [MaxShadingStops] stops a [Shading] holds: stops as it is when it is
// no longer, else without the stops that lie within one level of 8-bit
// colour of the straight line between those that stay, sharp edges kept, which
// shows the same. When more are left, sampled is true and the list holds the
// mean colours of as many equal lengths of the gradient, the end stops kept:
// what a device whose pixels are that long shows.
func FitStops(stops []ColorStop) (fitted []ColorStop, sampled bool) {
	if len(stops) <= MaxShadingStops {
		return stops, false
	}
	if out := straightStops(stops, MaxShadingStops); out != nil {
		return out, false
	}
	return meanStops(stops, MaxShadingStops), true
}

// SampledStops is the warning for a gradient [FitStops] samples.
const SampledStops = "a gradient of more than 1024 stops is drawn with as many of its colours"

// channels returns the channels of c.
func (c Color) channels() [4]float64 { return [4]float64{c.R, c.G, c.B, c.A} }

// straightStops returns stops without those within one level of 8-bit
// colour of the line between the ones it keeps, nil when it keeps more than
// n. The line from the last stop kept has to pass within that of every stop
// since: slopes holds the slopes that do, by channel.
func straightStops(stops []ColorStop, n int) []ColorStop {
	const slack = 1.0 / 255
	out := make([]ColorStop, 1, n)
	out[0] = stops[0]
	from := stops[0].Color.channels()
	free := [2]float64{math.Inf(-1), math.Inf(1)}
	slopes := [4][2]float64{free, free, free, free}
	for i := 1; i < len(stops); {
		if len(out) >= n {
			return nil
		}
		anchor, s := out[len(out)-1], stops[i]
		dx, to := s.Offset-anchor.Offset, s.Color.channels()
		fits := dx > 0
		for ch := range to {
			d := to[ch] - from[ch]
			fits = fits && d >= float64(slopes[ch][0]*dx) && d <= float64(slopes[ch][1]*dx)
		}
		if fits && i < len(stops)-1 {
			for ch := range to {
				d := to[ch] - from[ch]
				slopes[ch] = [2]float64{max(slopes[ch][0], (d-slack)/dx), min(slopes[ch][1], (d+slack)/dx)}
			}
			i++
			continue
		}
		if fits || !(dx > 0) || stops[i-1] == anchor {
			// The last stop, or one at the offset of the last kept: of
			// more than two at one offset, the first and the last show.
			if k := len(out); !(dx > 0) && k > 1 && out[k-2].Offset == s.Offset {
				out = out[:k-1]
			}
			out = append(out, s)
			i++
		} else {
			out = append(out, stops[i-1])
		}
		from = out[len(out)-1].Color.channels()
		slopes = [4][2]float64{free, free, free, free}
	}
	return out
}

// meanStops returns the first and the last of stops and between them, evenly
// apart, the mean colours of stops over n-1 equal lengths, each centred on its
// stop, the colours weighted by their alpha.
func meanStops(stops []ColorStop, n int) []ColorStop {
	first, last := stops[0], stops[len(stops)-1]
	step := (last.Offset - first.Offset) / float64(n-1)
	out := make([]ColorStop, 0, n)
	out = append(out, first)
	// seg is the last stop at or before the place reached.
	seg := 0
	for i := 1; i < n-1; i++ {
		at := first.Offset + float64(float64(i)*step)
		x, end := at-float64(step/2), at+float64(step/2)
		var sum [4]float64
		for x < end {
			for seg < len(stops)-2 && stops[seg+1].Offset <= x {
				seg++
			}
			a, b := stops[seg], stops[seg+1]
			next := min(end, b.Offset)
			if !(next > x) {
				break
			}
			// Simpson's rule is exact for a colour times its alpha,
			// both straight lines here.
			for k, w := range [3]float64{1, 4, 1} {
				t := (x + float64((next-x)*float64(k)/2) - a.Offset) / (b.Offset - a.Offset)
				ca, cb := a.Color.channels(), b.Color.channels()
				alpha := ca[3] + float64(t*(cb[3]-ca[3]))
				w = float64(w * (next - x) / 6)
				sum[3] += float64(w * alpha)
				for ch := range 3 {
					sum[ch] += float64(w * alpha * (ca[ch] + float64(t*(cb[ch]-ca[ch]))))
				}
			}
			x = next
		}
		c := Color{}
		if sum[3] > 0 {
			c = Color{R: min(sum[0]/sum[3], 1), G: min(sum[1]/sum[3], 1), B: min(sum[2]/sum[3], 1), A: min(sum[3]/step, 1)}
		}
		out = append(out, ColorStop{Offset: at, Color: c})
	}
	return append(out, last)
}
