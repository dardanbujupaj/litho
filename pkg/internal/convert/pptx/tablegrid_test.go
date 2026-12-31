package pptx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestTable_CellsPastTheGrid checks that a row of more cells than its table
// has columns says that it lost some.
func TestTable_CellsPastTheGrid(t *testing.T) {
	const cell = `<a:tc><a:txBody><a:bodyPr/><a:p><a:r><a:t>x</a:t></a:r></a:p></a:txBody></a:tc>`
	for cells, want := range map[string]int{cell: 0, cell + cell: 1} {
		_, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="4" name="t"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr>` +
			`<p:xfrm><a:off x="0" y="0"/><a:ext cx="914400" cy="914400"/></p:xfrm><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table">` +
			`<a:tbl><a:tblPr/><a:tblGrid><a:gridCol w="914400"/></a:tblGrid><a:tr h="370840">` + cells + `</a:tr></a:tbl></a:graphicData></a:graphic></p:graphicFrame>`}}})
		got := 0
		for _, w := range warnings {
			if w.Code == warn.PartMalformed && w.Effect == warn.Omitted {
				got++
			}
		}
		if got != want {
			t.Errorf("%d warnings of cells left out, want %d: %+v", got, want, warnings)
		}
	}
}
