package svg

import "testing"

// TestDraw_TextPaintBox locks that a gradient paints across the whole text
// element, not across each of its runs.
func TestDraw_TextPaintBox(t *testing.T) {
	src := `<svg width="100" height="100"><linearGradient id="g"><stop offset="0.5" stop-color="red"/><stop offset="0.5" stop-color="blue"/></linearGradient>
<text x="10" y="60" font-family="Ahem" font-size="40" fill="none" stroke="url(#g)" stroke-width="6">X<tspan dx="0">X</tspan></text></svg>`
	checkProbes(t, draw(t, src, 100, 100), 40, []probe{
		{10, 48, red}, {30, 28, red}, {40, 28, red}, {60, 28, blue}, {80, 28, blue}, {90, 48, blue},
	})
}
