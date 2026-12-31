package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestStatedLang_Table checks that the text of a table counts when a
// presentation that states no language takes the one of its text.
func TestStatedLang_Table(t *testing.T) {
	t.Parallel()
	st := arial(12)
	st.Lang = "fr-FR"
	table := &Shape{Kind: KindTable, Table: &Table{
		ColumnWidths: []float64{200},
		Rows:         []TableRow{{Height: 20, Cells: []TableCell{{ColSpan: 1, RowSpan: 1, Text: &TextBody{Paragraphs: []Paragraph{para("Bonjour", st)}}}}}},
	}}
	table.Box.Width, table.Box.Height = 200, 20
	if got := convertBuilt(t, deck(&Slide{Shapes: []*Shape{table}}), office.Options{}).Metadata.Lang; got != "fr-FR" {
		t.Errorf("a deck of one French table is in %q, want fr-FR", got)
	}
}
