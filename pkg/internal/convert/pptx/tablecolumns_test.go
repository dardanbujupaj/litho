package pptx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestTable_WithoutColumns checks that a table whose grid has no column says
// that it is left out.
func TestTable_WithoutColumns(t *testing.T) {
	t.Parallel()
	_, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="4" name="t"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr>` +
		`<p:xfrm><a:off x="0" y="0"/><a:ext cx="914400" cy="914400"/></p:xfrm><a:graphic><a:graphicData uri="` + uriTable + `">` +
		`<a:tbl><a:tblPr/><a:tblGrid/><a:tr h="370840"><a:tc><a:txBody><a:bodyPr/><a:p><a:r><a:t>x</a:t></a:r></a:p></a:txBody></a:tc></a:tr></a:tbl></a:graphicData></a:graphic></p:graphicFrame>`}}})
	if len(warnings) != 1 || warnings[0].Code != warn.PartMalformed || warnings[0].Effect != warn.Omitted {
		t.Errorf("warnings %+v, want one of the table left out", warnings)
	}
}
