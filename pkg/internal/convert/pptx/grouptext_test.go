package pptx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestText_FilledAsItsGroup checks that text of grpFill takes the fill of its
// shape's group: the color of a solid one, the stops of a gradient, and the
// text color with a warning when the group has none.
func TestText_FilledAsItsGroup(t *testing.T) {
	t.Parallel()
	const gradient = `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="100000"><a:srgbClr val="0000FF"/></a:gs></a:gsLst><a:lin ang="0"/></a:gradFill>`
	for _, tc := range []struct {
		name, fill string
		color      css.Color
		stops      bool
		warnings   int
	}{
		{"solid", `<a:solidFill><a:srgbClr val="00FF00"/></a:solidFill>`, css.Color{G: 1, A: 1}, false, 0},
		{"gradient", gradient, css.Color{R: 1, A: 1}, true, 0},
		{"none", ``, css.Color{A: 1}, false, 1},
	} {
		doc, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: `<p:grpSp><p:nvGrpSpPr><p:cNvPr id="5" name="G"/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr>` + tc.fill + `</p:grpSpPr>` +
			`<p:sp><p:nvSpPr><p:cNvPr id="6" name="T"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="914400" cy="914400"/></a:xfrm></p:spPr>` +
			`<p:txBody><a:bodyPr/><a:p><a:r><a:rPr><a:grpFill/></a:rPr><a:t>x</a:t></a:r></a:p></p:txBody></p:sp></p:grpSp>`}}})
		if len(warnings) != tc.warnings {
			t.Errorf("%s: warnings %+v, want %d", tc.name, warnings, tc.warnings)
		}
		st := doc.Slides[0].Shapes[0].Kids[0].Text.Paragraphs[0].Runs[0].Style
		stops := 0
		if st.Paint != nil {
			stops = len(st.Paint.Gradient)
		}
		if st.Color != tc.color || (stops >= 2) != tc.stops {
			t.Errorf("%s: color %+v with %d stops, want %+v and a gradient: %v", tc.name, st.Color, stops, tc.color, tc.stops)
		}
	}
}
