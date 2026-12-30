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

// TestTable_RepeatedCells checks that the places of a cell its element
// repeats share its text, read once, and that a banded table still gives
// each its own style.
func TestTable_RepeatedCells(t *testing.T) {
	tb := firstShape(t, flat{
		styles: `<style:style style:name="odd" style:family="table-cell"><loext:graphic-properties draw:fill="solid" draw:fill-color="#ff0000"/></style:style>` +
			`<style:style style:name="even" style:family="table-cell"><loext:graphic-properties draw:fill="solid" draw:fill-color="#0000ff"/></style:style>` +
			`<table:table-template table:name="banded"><table:body table:style-name="even"/><table:odd-rows table:style-name="odd"/></table:table-template>`,
		body: page(`<draw:frame svg:width="8cm" svg:height="3cm"><table:table table:template-name="banded" table:use-banding-rows-styles="true"><table:table-column table:number-columns-repeated="2"/>` +
			`<table:table-row table:number-rows-repeated="3"><table:table-cell table:number-columns-repeated="2"><text:p>x</text:p></table:table-cell></table:table-row></table:table></draw:frame>`),
	}).Table
	if tb == nil || len(tb.Rows) != 3 || len(tb.Rows[2].Cells) != 2 {
		t.Fatalf("table read as %+v, want 3 rows of 2 cells", tb)
	}
	first := tb.Rows[0].Cells[0]
	if first.Text == nil || first.Text != tb.Rows[0].Cells[1].Text || first.Text != tb.Rows[2].Cells[0].Text {
		t.Error("the places of a repeated cell do not share its text")
	}
	if a, b := first.Fill.Color, tb.Rows[1].Cells[0].Fill.Color; a.R != 1 || b.B != 1 {
		t.Errorf("the rows are filled with %v and %v, want red and blue", a, b)
	}
}
