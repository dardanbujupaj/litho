package pptx

import (
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRead_ReportsMissingParts reads a slide whose picture names no
// relationship, or whose relationships part does not parse: each is reported
// as a workbook's is.
func TestRead_ReportsMissingParts(t *testing.T) {
	t.Parallel()
	pic := `<p:pic><p:nvPicPr><p:cNvPr id="4" name="P"/><p:cNvPicPr/><p:nvPr/></p:nvPicPr><p:blipFill><a:blip r:embed="rIdP"/></p:blipFill>` +
		`<p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="508000" cy="254000"/></a:xfrm></p:spPr></p:pic>`
	for name, tc := range map[string]struct {
		rels string
		code warn.Code
		want string
	}{
		"picture": {"", warn.PictureMissing, "a picture whose part is missing is left out"},
		"rels":    {"<Rel", warn.PartMalformed, "the relationships of ppt/slides/slide1.xml do not parse; the parts they lead to are left out: "},
	} {
		files := deckFiles(testDeck{slides: []testSlide{{tree: pic}}})
		if tc.rels != "" {
			files["ppt/slides/_rels/slide1.xml.rels"] = tc.rels
		}
		pkg, err := ooxml.Open(t.Context(), zipFiles(t, files))
		if err != nil {
			t.Fatal(err)
		}
		_, _, warnings, err := read(t.Context(), pkg, testFonts(t), office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(warnings, func(w typeset.Warning) bool {
			return w.Code == tc.code && w.Effect == warn.Omitted && strings.HasPrefix(w.Message, tc.want)
		}) {
			t.Errorf("%s: warnings %+v, want %q", name, warnings, tc.want)
		}
	}
}
