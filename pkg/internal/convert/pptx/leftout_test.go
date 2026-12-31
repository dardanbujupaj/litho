package pptx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRead_LeftOutContentIsWarned checks that an ink stroke that names no
// place, an embedded object whose picture names none and notes that are not a
// notes slide say that they are left out.
func TestRead_LeftOutContentIsWarned(t *testing.T) {
	t.Parallel()
	for name, d := range map[string]testDeck{
		"an ink stroke": {
			slides: []testSlide{{rels: `<Relationship Id="rIdV" Type="` + relVMLDrawing + `" Target="../drawings/vmlDrawing1.vml"/>`}},
			parts:  map[string]string{"ppt/drawings/vmlDrawing1.vml": `<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office"><v:shape id="pen" path="m0,0l10,10e"><o:ink i="AA=="/></v:shape></xml>`},
		},
		"an embedded object": {slides: []testSlide{{tree: `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="4" name="o"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr>` +
			`<p:xfrm><a:off x="0" y="0"/><a:ext cx="914400" cy="914400"/></p:xfrm><a:graphic><a:graphicData uri="` + uriOLE + `">` +
			`<p:oleObj><p:embed/><p:pic><p:blipFill><a:blip/></p:blipFill><p:spPr/></p:pic></p:oleObj></a:graphicData></a:graphic></p:graphicFrame>`}}},
		"notes": {
			slides: []testSlide{{notes: `<p:sp/>`}},
			parts:  map[string]string{"ppt/notesSlides/notesSlide1.xml": `<p:sld ` + nsDecl + `/>`},
		},
	} {
		_, warnings := readDeck(t, d)
		if len(warnings) != 1 || warnings[0].Effect != warn.Omitted {
			t.Errorf("%s left out: warnings %+v, want one", name, warnings)
		}
	}
}
