package svg

import "testing"

// TestDraw_SymbolViewport locks the viewport a symbol opens: where its x and
// y put it, the size its own width and height give it, and what the
// percentages in it resolve against, without a viewBox too.
func TestDraw_SymbolViewport(t *testing.T) {
	tests := []struct {
		name, src string
		probes    []probe
	}{
		{
			"percentages of the size of the use",
			`<symbol id="s"><rect width="100%" height="50%" fill="lime"/></symbol><use href="#s" x="10" y="20" width="50" height="40"/>`,
			[]probe{{55, 35, lime}, {55, 45, white}, {65, 35, white}},
		},
		{
			"its own size and place",
			`<symbol id="s" x="10" y="5" width="30" height="20"><rect width="100%" height="50%" fill="lime"/></symbol><use href="#s" x="10" y="20"/>`,
			[]probe{{45, 30, lime}, {45, 40, white}, {55, 30, white}, {15, 30, white}},
		},
		{
			"clipped to its box",
			`<symbol id="s" x="10" width="30" height="20"><rect width="100" height="100" fill="lime"/></symbol><use href="#s"/>`,
			[]probe{{5, 10, white}, {35, 10, lime}, {45, 10, white}, {35, 25, white}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkProbes(t, draw(t, `<svg width="100" height="100">`+tt.src+`</svg>`, 100, 100), 10, tt.probes)
		})
	}
}
