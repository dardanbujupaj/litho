package pptx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRead_ShapeWithoutPosition checks that a shape, a picture and a graphic
// frame without a transform say that they are left out, and that a placeholder
// no layer places, which PowerPoint does not print, says nothing.
func TestRead_ShapeWithoutPosition(t *testing.T) {
	t.Parallel()
	const nv = `<p:cNvPr id="3" name="x"/>`
	for name, tc := range map[string]struct {
		tree string
		want int
	}{
		"shape":       {`<p:sp><p:nvSpPr>` + nv + `<p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr/></p:sp>`, 1},
		"picture":     {`<p:pic><p:nvPicPr>` + nv + `<p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill/><p:spPr/></p:pic>`, 1},
		"frame":       {`<p:graphicFrame><p:nvGraphicFramePr>` + nv + `<p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr></p:graphicFrame>`, 1},
		"placeholder": {phShape("P", "body", 77, 0, 0, 0, 0, para("x")), 0},
	} {
		_, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: tc.tree}}})
		if len(warnings) != tc.want || tc.want > 0 && warnings[0].Effect != warn.Omitted {
			t.Errorf("%s: warnings %+v, want %d", name, warnings, tc.want)
		}
	}
}
