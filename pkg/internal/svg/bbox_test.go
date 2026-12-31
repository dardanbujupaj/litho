package svg

import "testing"

// TestDraw_BoundingBox locks the bounding box masks, clip paths and filters
// resolve in, through what they show of an element.
func TestDraw_BoundingBox(t *testing.T) {
	const defs = `<mask id="all"><rect width="100" height="100" fill="white"/></mask>
<mask id="half" maskContentUnits="objectBoundingBox"><rect width="0.5" height="1" fill="white"/></mask>
<clipPath id="left" clipPathUnits="objectBoundingBox"><rect width="0.5" height="1"/></clipPath>
<clipPath id="top" clipPathUnits="objectBoundingBox"><rect width="1" height="0.5"/></clipPath>
<filter id="f"><feOffset dx="0"/></filter>
<symbol id="s" viewBox="0 0 4 4"><rect width="4" height="4" fill="lime"/></symbol>`
	const font = ` font-family="Ahem" font-size="20" fill="lime"`
	tests := []struct {
		name, src string
		probes    []probe
	}{
		{
			"text-masked", `<text x="10" y="50" mask="url(#all)"` + font + `>XX</text>`,
			[]probe{{15, 44, lime}, {45, 44, lime}, {60, 44, white}},
		},
		{
			"text-mask-content", `<text x="10" y="50" mask="url(#half)"` + font + `>XX</text>`,
			[]probe{{20, 44, lime}, {40, 44, white}},
		},
		{
			"text-clipped", `<text x="10" y="50" clip-path="url(#left)"` + font + `>XX</text>`,
			[]probe{{20, 44, lime}, {40, 44, white}},
		},
		{
			"text-filtered", `<text x="10" y="50" filter="url(#f)"` + font + `>XX</text>`,
			[]probe{{20, 44, lime}, {40, 44, lime}, {60, 44, white}},
		},
		{
			"text-on-a-path", `<path id="p" d="M10 50H90" fill="none"/><text clip-path="url(#left)"` + font + `><textPath href="#p">XX</textPath></text>`,
			[]probe{{20, 44, lime}, {40, 44, white}},
		},
		{
			"group-of-text", `<g mask="url(#all)"><rect width="10" height="10" fill="red"/><text x="50" y="80"` + font + `>XX</text></g>`,
			[]probe{{5, 5, red}, {80, 74, lime}},
		},
		{
			"nested-svg", `<g mask="url(#half)"><svg x="50" y="50" width="40" height="40" viewBox="0 0 4 4"><rect width="4" height="4" fill="lime"/></svg></g>`,
			[]probe{{60, 70, lime}, {80, 70, white}},
		},
		{
			"symbol", `<use href="#s" x="50" y="50" width="40" height="40" mask="url(#half)"/>`,
			[]probe{{60, 70, lime}, {80, 70, white}},
		},
		{
			"symbol-moved", `<symbol id="m" transform="translate(50 50)"><rect width="40" height="40" fill="lime"/></symbol><use href="#m" mask="url(#half)"/>`,
			[]probe{{60, 70, lime}, {80, 70, white}, {10, 10, white}},
		},
		{
			"switch", `<g mask="url(#half)"><switch><rect width="40" height="100" fill="lime"/><rect width="100" height="100"/></switch></g>`,
			[]probe{{10, 50, lime}, {30, 50, white}},
		},
		{
			"failed-condition", `<g mask="url(#half)"><rect width="40" height="100" fill="lime"/><rect width="100" height="100" requiredExtensions="x"/></g>`,
			[]probe{{10, 50, lime}, {30, 50, white}},
		},
		{
			"curve", `<g clip-path="url(#top)"><path d="M0 100C0 -33 100 -33 100 100" fill="lime"/></g>`,
			[]probe{{50, 45, lime}, {50, 60, white}},
		},
		{
			// The p of Ahem fills the descent of its cell alone.
			"text-turned-about", `<text x="10" y="50" style="transform:scale(1,-1);transform-box:fill-box;transform-origin:center"` + font + `>p</text>`,
			[]probe{{20, 36, lime}, {20, 52, white}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkProbes(t, draw(t, `<svg width="100" height="100"><defs>`+defs+`</defs>`+tt.src+`</svg>`, 100, 100), 40, tt.probes)
		})
	}
}
