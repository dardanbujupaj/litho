package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestTable_TextUnderASpan checks that the text of a cell another one spans,
// and that is not marked as covered, says that it is left out.
func TestTable_TextUnderASpan(t *testing.T) {
	for _, covered := range []bool{true, false} {
		cell := func(s string) TableCell {
			return TableCell{Text: &TextBody{Wrap: true, Paragraphs: []Paragraph{para(s, arial(12))}}}
		}
		wide, under := cell("wide"), cell("under")
		wide.ColSpan, under.Covered = 2, covered
		sh := box(0, 0, 200, 40)
		sh.Kind, sh.Text = KindTable, nil
		sh.Table = &Table{ColumnWidths: []float64{100, 100}, Rows: []TableRow{{Height: 40, Cells: []TableCell{wide, under}}}}
		if warned := len(convertBuilt(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{}).Warnings) > 0; warned == covered {
			t.Errorf("covered %v: warned %v", covered, warned)
		}
	}
}
