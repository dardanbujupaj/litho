package pptx

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

func TestTable_BackgroundUnderTheCells(t *testing.T) {
	t.Parallel()
	frame := `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="3" name="T"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="0" y="0"/><a:ext cx="254000" cy="254000"/></p:xfrm>` +
		`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl><a:tblPr bandRow="1"><a:tableStyleId>{AB}</a:tableStyleId></a:tblPr><a:tblGrid><a:gridCol w="127000"/></a:tblGrid>` +
		`<a:tr h="127000"><a:tc><a:tcPr/></a:tc></a:tr><a:tr h="127000"><a:tc><a:tcPr/></a:tc></a:tr><a:tr h="127000"><a:tc><a:tcPr><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></a:tcPr></a:tc></a:tr>` +
		`</a:tbl></a:graphicData></a:graphic></p:graphicFrame>`
	style := func(bg string) string {
		return `<a:tblStyleLst xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" def="{AB}"><a:tblStyle styleId="{AB}" styleName="x">` + bg +
			`<a:wholeTbl><a:tcStyle><a:fill><a:noFill/></a:fill></a:tcStyle></a:wholeTbl>` +
			`<a:band1H><a:tcStyle><a:fill><a:solidFill><a:srgbClr val="FF0000"><a:alpha val="40000"/></a:srgbClr></a:solidFill></a:fill></a:tcStyle></a:band1H></a:tblStyle></a:tblStyleLst>`
	}
	tests := []struct {
		name                string
		bg                  string
		band1, band2, owned uint32
	}{
		// Red at 40% over white; the band without a fill shows white; the
		// cell's own opaque fill stays.
		{"solid", `<a:tblBg><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill></a:tblBg>`, 0xFF9999, 0xFFFFFF, 0x00FF00},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc, _ := readDeck(t, testDeck{slides: []testSlide{{tree: frame}}, parts: map[string]string{"ppt/tableStyles.xml": style(tt.bg)}})
			rows := doc.Slides[0].Shapes[0].Table.Rows
			b1, b2, own := rows[0].Cells[0].Fill, rows[1].Cells[0].Fill, rows[2].Cells[0].Fill
			for _, f := range []slides.Fill{b1, b2, own} {
				if f.Kind != slides.FillSolid || f.Color.A != 1 {
					t.Fatalf("fill %+v, want opaque solid", f)
				}
			}
			if tt.band1 != 0 && (!sameColor(b1.Color, rgb(tt.band1)) || !sameColor(b2.Color, rgb(tt.band2))) {
				t.Errorf("bands %+v %+v", b1.Color, b2.Color)
			}
			if !sameColor(own.Color, rgb(tt.owned)) {
				t.Errorf("own fill %+v", own.Color)
			}
		})
	}
	// The theme's second fill style, a gradient, paints the whole table
	// under the cells, which keep their own fills: the band translucent,
	// the other band none.
	doc, _ := readDeck(t, testDeck{slides: []testSlide{{tree: frame}}, parts: map[string]string{"ppt/tableStyles.xml": style(`<a:tblBg><a:fillRef idx="2"><a:schemeClr val="accent1"/></a:fillRef></a:tblBg>`)}})
	tbl := doc.Slides[0].Shapes[0].Table
	if tbl.Background == nil || tbl.Background.Kind != slides.FillGradient {
		t.Fatalf("background %+v, want the gradient", tbl.Background)
	}
	if b1, b2 := tbl.Rows[0].Cells[0].Fill, tbl.Rows[1].Cells[0].Fill; b1.Kind != slides.FillSolid || b1.Color.A >= 1 || b2.Kind != slides.FillNone {
		t.Errorf("bands %+v %+v, want the translucent band and none", b1, b2)
	}
}

func TestTable_CellWritingModes(t *testing.T) {
	t.Parallel()
	cell := func(vert string) string {
		return `<a:tc><a:txBody><a:bodyPr/><a:p><a:r><a:t>x</a:t></a:r></a:p></a:txBody><a:tcPr vert="` + vert + `"/></a:tc>`
	}
	frame := `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="3" name="T"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="0" y="0"/><a:ext cx="254000" cy="254000"/></p:xfrm>` +
		`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl><a:tblPr/><a:tblGrid><a:gridCol w="127000"/><a:gridCol w="127000"/><a:gridCol w="127000"/></a:tblGrid>` +
		`<a:tr h="127000">` + cell("eaVert") + cell("wordArtVert") + cell("vert270") + `</a:tr></a:tbl></a:graphicData></a:graphic></p:graphicFrame>`
	cells := oneSlide(t, frame).Shapes[0].Table.Rows[0].Cells
	for i, want := range []css.WritingMode{css.VerticalRL, css.HorizontalTB, css.SidewaysLR} {
		if got := cells[i].Text.Vertical; got != want {
			t.Errorf("cell %d writing mode %v, want %v", i, got, want)
		}
	}
}

// TestTable_NoStyleIsTableGrid checks that a table naming no style takes
// "No Style, Table Grid", whatever the presentation's default style, as
// PowerPoint prints it.
func TestTable_NoStyleIsTableGrid(t *testing.T) {
	t.Parallel()
	frame := `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="3" name="T"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="0" y="0"/><a:ext cx="254000" cy="254000"/></p:xfrm>` +
		`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl><a:tblPr firstRow="1" bandRow="1"/><a:tblGrid><a:gridCol w="127000"/></a:tblGrid>` +
		`<a:tr h="127000"><a:tc><a:tcPr/></a:tc></a:tr></a:tbl></a:graphicData></a:graphic></p:graphicFrame>`
	style := `<a:tblStyleLst xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" def="{AB}"><a:tblStyle styleId="{AB}" styleName="x">` +
		`<a:wholeTbl><a:tcStyle><a:fill><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></a:fill></a:tcStyle></a:wholeTbl></a:tblStyle></a:tblStyleLst>`
	doc, _ := readDeck(t, testDeck{slides: []testSlide{{tree: frame}}, parts: map[string]string{"ppt/tableStyles.xml": style}})
	cell := doc.Slides[0].Shapes[0].Table.Rows[0].Cells[0]
	if cell.Fill.Kind != slides.FillNone {
		t.Errorf("fill %+v, want none", cell.Fill)
	}
	for side, b := range cell.Borders {
		if b.Width != 1 || !sameColor(b.Color, rgb(0x000000)) {
			t.Errorf("border %d %+v, want a black point", side, b)
		}
	}
}

func TestBuiltinTableStyle(t *testing.T) {
	t.Parallel()
	t.Run("every style parses and shapes the whole table", func(t *testing.T) {
		if got := len(builtinStyles); got != 74 {
			t.Errorf("%d built-in styles, want 74", got)
		}
		for id := range builtinStyles {
			style := builtinTableStyle(t.Context(), strings.ToLower(id))
			if style == nil || style.Child(ooxml.NSA, "wholeTbl") == nil {
				t.Errorf("built-in style %s has no a:wholeTbl", id)
			}
		}
	})

	for _, tc := range []struct {
		name, id, part, want string
	}{
		{"an accent heads Medium Style 2 in bold", "{21E4AEA4-8DFA-4A89-87EB-49C32662AFE0}", "firstRow", `<a:tcTxStyle b="on"><a:fontRef idx="minor"/><a:schemeClr val="lt1"/></a:tcTxStyle><a:tcStyle><a:tcBdr><a:bottom><a:ln w="38100" cmpd="sng">`},
		{"Medium Style 1 fills its first row with its accent", "{9DCAF9ED-07DC-4A11-8D7F-57B35C25682E}", "firstRow", `<a:solidFill><a:schemeClr val="accent2">`},
		{"Dark Style 2 heads an accent with the next one", "{0660B408-B3CF-4A94-85FC-2B1E0A45F4A2}", "firstRow", `<a:solidFill><a:schemeClr val="accent2">`},
		{"Dark Style 1 tints the dark colour", "{E8034E78-7F5D-4C2E-B375-FC64B27BC917}", "wholeTbl", `<a:schemeClr val="dk1"><a:tint val="20000"/>`},
		{"Dark Style 1 shades an accent", "{125E5076-3810-47DD-B79F-674D7AD40C01}", "band1H", `<a:schemeClr val="accent1"><a:shade val="60000"/>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, ok := builtinTableStyleXML(tc.id)
			if !ok {
				t.Fatalf("builtinTableStyleXML(%s) = false", tc.id)
			}
			_, part, _ := strings.Cut(src, "<a:"+tc.part+">")
			part, _, _ = strings.Cut(part, "</a:"+tc.part+">")
			if !strings.Contains(part, tc.want) {
				t.Errorf("%s of %s = %s, want it to hold %s", tc.part, tc.id, part, tc.want)
			}
		})
	}

	if _, ok := builtinTableStyleXML("{00000000-0000-0000-0000-000000000000}"); ok {
		t.Error("an ID that is not built in has a style")
	}
}
