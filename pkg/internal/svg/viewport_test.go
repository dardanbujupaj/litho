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

// TestDraw_SymbolTransform locks where the transform of a symbol, or of an svg,
// that a use draws applies: after the x and y of the use, before the symbol's
// own x and y, its clip and its viewBox, with percentages of the viewport
// around the use.
func TestDraw_SymbolTransform(t *testing.T) {
	const square = `<rect width="10" height="10" fill="lime"/>`
	tests := []struct {
		name, src string
		probes    []probe
	}{
		{
			"after the place of the use",
			`<symbol id="s" transform="scale(4)">` + square + `</symbol><use href="#s" x="20" y="10"/>`,
			[]probe{{15, 30, white}, {25, 15, lime}, {55, 45, lime}, {65, 30, white}, {70, 45, white}},
		},
		{
			"before the place of the symbol",
			`<symbol id="s" transform="scale(4)" x="5" y="10">` + square + `</symbol><use href="#s"/>`,
			[]probe{{15, 60, white}, {25, 45, lime}, {55, 75, lime}, {65, 60, white}},
		},
		{
			"before the viewBox",
			`<symbol id="s" transform="translate(40 0)" viewBox="0 0 10 10">` + square + `</symbol><use href="#s" width="50" height="50"/>`,
			[]probe{{35, 25, white}, {45, 25, lime}, {85, 45, lime}, {95, 25, white}},
		},
		{
			"over the clip",
			`<symbol id="s" transform="scale(2)"><rect width="50" height="50" fill="lime"/></symbol><use href="#s" width="20" height="30"/>`,
			[]probe{{35, 55, lime}, {45, 55, white}, {35, 65, white}},
		},
		{
			"percentages",
			`<symbol id="s" style="transform:translate(50%,20%)">` + square + `</symbol><use href="#s" width="40" height="40"/>`,
			[]probe{{45, 25, white}, {55, 25, lime}, {55, 35, white}},
		},
		{
			"svg",
			`<defs><svg id="s" transform="translate(40 40)">` + square + `</svg></defs><use href="#s"/>`,
			[]probe{{5, 5, white}, {45, 45, lime}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkProbes(t, draw(t, `<svg width="100" height="100">`+tt.src+`</svg>`, 100, 100), 10, tt.probes)
		})
	}
}
