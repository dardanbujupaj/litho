package odp

import (
	"strings"
	"testing"
)

// TestLine_SharedDashes checks that the lines of one stroke dash and one
// width share its dash array, which may be long, and that another width has
// its own.
func TestLine_SharedDashes(t *testing.T) {
	line := func(style string) string {
		return `<draw:rect draw:style-name="` + style + `" svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="2cm"/>`
	}
	doc, _ := read(t, flat{
		styles: `<draw:stroke-dash draw:name="dots" draw:style="rect" draw:dots1="10000" draw:dots1-length="0.1cm" draw:distance="0.1cm"/>`,
		auto: strings.NewReplacer("WIDTH", "0.1cm", "NAME", "thin").Replace(dashedStyle) + strings.NewReplacer("WIDTH", "0.5cm", "NAME", "thick").Replace(dashedStyle) +
			`<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="28cm" fo:page-height="15.75cm"/></style:page-layout>`,
		master: `<style:master-page style:name="Default" style:page-layout-name="pm1"/>`,
		body:   page(line("thin") + line("thin") + line("thick")),
	}.bytes())
	s := doc.Slides[0].Shapes
	if len(s) != 3 || len(s[0].Line.Dash) != 20_000 || len(s[2].Line.Dash) != 20_000 {
		t.Fatalf("%d shapes read, want 3 of 20000 dashes and gaps", len(s))
	}
	if &s[0].Line.Dash[0] != &s[1].Line.Dash[0] {
		t.Error("two lines of one dash and one width hold two copies of it")
	}
	if &s[0].Line.Dash[0] == &s[2].Line.Dash[0] {
		t.Error("two lines of two widths share a dash array")
	}
}

// dashedStyle is a graphic style of a dashed line.
const dashedStyle = `<style:style style:name="NAME" style:family="graphic"><style:graphic-properties draw:stroke="dash" draw:stroke-dash="dots" svg:stroke-width="WIDTH"/></style:style>`
