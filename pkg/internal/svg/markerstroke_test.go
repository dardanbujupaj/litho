package svg

import "testing"

// TestDraw_MarkersOfARewrittenStroke locks that the markers of a line, a
// polyline and a polygon stand on its vertices when its stroke is drawn from
// another outline: one that does not scale, or the caps of a line of no length.
func TestDraw_MarkersOfARewrittenStroke(t *testing.T) {
	const tip = `<marker id="m" markerWidth="10" markerHeight="10" refX="5" refY="5" markerUnits="userSpaceOnUse"><rect width="10" height="10" fill="red"/></marker>`
	for _, tt := range []struct {
		name, src string
		probes    []probe
	}{
		{
			"non-scaling-stroke", `<svg width="100" height="100" viewBox="0 0 50 50">` + tip +
				`<polyline points="10 10 40 10" stroke="blue" vector-effect="non-scaling-stroke" marker-end="url(#m)"/></svg>`,
			[]probe{{80, 20, red}, {73, 13, red}, {87, 27, red}, {40, 35, white}},
		},
		{
			"line of no length", `<svg width="100" height="100">` + tip +
				`<line x1="50" y1="50" x2="50" y2="50" stroke="blue" stroke-width="4" stroke-linecap="round" marker-end="url(#m)"/></svg>`,
			[]probe{{50, 50, red}, {46, 46, red}, {54, 54, red}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) { checkProbes(t, draw(t, tt.src, 100, 100), 40, tt.probes) })
	}
}
