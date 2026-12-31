package svg

import "testing"

// TestDraw_TextPastTheShapingSize locks that a font size past the largest
// one the text package shapes at draws at its size, as in a drawing whose
// view box counts in small units.
func TestDraw_TextPastTheShapingSize(t *testing.T) {
	const font = ` font-family="Ahem" font-size="4000" fill="lime"`
	tests := []struct {
		name, src string
		probes    []probe
	}{
		{
			"plain", `<text x="1000" y="5000"` + font + `>XX</text>`,
			[]probe{{12, 48, lime}, {88, 48, lime}, {30, 20, lime}, {5, 48, white}, {93, 48, white}, {30, 14, white}},
		},
		{
			"anchored", `<text x="9000" y="5000" text-anchor="end"` + font + `>XX</text>`,
			[]probe{{12, 48, lime}, {88, 48, lime}, {5, 48, white}, {93, 48, white}},
		},
		{
			"stroked", `<text x="2000" y="5000" stroke="red" stroke-width="1000"` + font + `>X</text>`,
			[]probe{{17, 40, red}, {40, 40, lime}, {63, 40, red}, {12, 40, white}, {68, 40, white}},
		},
		{
			"stroke-of-the-fill", `<text x="2000" y="5000" stroke="lime" stroke-width="1000"` + font + `>X</text>`,
			[]probe{{17, 40, lime}, {63, 40, lime}, {12, 40, white}, {68, 40, white}},
		},
		{
			"on-a-path", `<path id="p" d="M1000 5000H9500" fill="none"/><text` + font + `><textPath href="#p">XX</textPath></text>`,
			[]probe{{12, 48, lime}, {88, 48, lime}, {30, 20, lime}, {5, 48, white}, {93, 48, white}},
		},
		{
			"clip", `<clipPath id="c"><text x="1000" y="5000"` + font + `>XX</text></clipPath><rect width="10000" height="10000" fill="lime" clip-path="url(#c)"/>`,
			[]probe{{12, 48, lime}, {88, 48, lime}, {5, 48, white}, {30, 14, white}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkProbes(t, draw(t, `<svg width="100" height="100" viewBox="0 0 10000 10000">`+tt.src+`</svg>`, 100, 100), 40, tt.probes)
		})
	}
}
