package docx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestBuild_LargerTilesAreWarned checks that a shape whose picture fill repeats
// more often than one may says that its tiles are larger.
func TestBuild_LargerTilesAreWarned(t *testing.T) {
	t.Parallel()
	for scale, want := range map[string]int{"100": 1, "100000": 0} {
		b := build(t, `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="6350000" cy="6350000"/><wp:docPr id="3" name="s"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">`+
			`<wps:wsp><wps:spPr><a:prstGeom prst="rect"/><a:blipFill><a:blip r:embed="rIda"/><a:tile sx="`+scale+`" sy="`+scale+`"/></a:blipFill></wps:spPr><wps:bodyPr/></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`,
			map[string]string{"word/media/a.png": pngData(t, 4, 4)})
		got := 0
		for _, w := range b.d.warnings {
			if w.Code == warn.LimitReached && w.Effect == warn.Approximated {
				got++
			}
		}
		if got != want {
			t.Errorf("tiles at %s of 100000: warnings %+v, want %d", scale, b.d.warnings, want)
		}
	}
}
