package sheet

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestApplyLinks links the cells of the formulas that call HYPERLINK to the
// places they compute, and no other: not one that has a link, shows nothing,
// reads a linked cell, or whose formula is not computed or gives another value.
func TestApplyLinks(t *testing.T) {
	t.Parallel()
	text := func(s string) Value { return Value{Kind: Text, Text: s} }
	sh := &Sheet{Name: "S", Rows: []Row{
		{Index: 0, Cells: []Cell{{Column: 0, Value: text("x")}, {Column: 1, Value: text("#Data!A5")}}},
		{Index: 1, Cells: []Cell{{Column: 0, Value: text("x")}, {Column: 1, Value: text("#Data!A6")}, {Column: 2, Formula: "HYPERLINK(B1)", NoResult: true}}},
	}}
	for i := 2; i < 14; i++ {
		sh.Rows = append(sh.Rows, Row{Index: i, Cells: []Cell{{Column: 0, Value: text("x")}}})
	}
	sh.Rows[3].Cells[0].Href = "https://own.example/"
	sh.Rows[4].Cells[0].Value = Value{}
	doc := newDoc(sh)
	doc.Sheets = append(doc.Sheets, &Sheet{Name: "Data"})
	doc.ExcelRules = true
	doc.Names = []DefinedName{{Name: "Spot", Sheet: -1, Formula: "Data!$B$3:$C$4"}, {Name: "Sum", Sheet: -1, Formula: "1+1"}}
	doc.LinkFormulas = []LinkFormula{
		{Row: 0, Formula: `HYPERLINK(B1,"by cell")`},
		{Row: 1, Formula: `HYPERLINK(B1,"by cell")`, Rows: 1},
		{Row: 2, Formula: `IF(1=1,HYPERLINK("#"&"Data!A1"),"")`},
		{Row: 3, Formula: `HYPERLINK(B1)`},
		{Row: 4, Formula: `HYPERLINK(B1)`},
		{Row: 5, Formula: `IF(1=2,HYPERLINK(B1),C2)`},
		{Row: 6, Formula: `HYPERLINK("#sp"&"ot")`},
		{Row: 7, Formula: `HYPERLINK("#A"&9)`},
		{Row: 8, Formula: `HYPERLINK("#Da"&"ta")`},
		{Row: 9, Formula: `HYPERLINK("https://example.com/?q="&2*2,"web")`},
		{Row: 10, Formula: `HYPERLINK(B1)&"!"`},
		{Row: 11, Formula: `HYPERLINK(UNKNOWN(B1))`},
		{Row: 12, Formula: `HYPERLINK("#S"&"um")`},
		{Row: 13, Formula: `HYPERLINK(1/0)`},
		{Row: 40, Formula: `HYPERLINK(B1)`},
		{Sheet: 7, Formula: `HYPERLINK(B1)`},
	}
	b := newBuilder(t.Context(), doc, pinnedFonts(t), office.Options{})
	out, err := b.applyLinks(doc)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"#Data!A5", "#Data!A6", "#Data!A1", "https://own.example/", "", "", "#Data!B3", "#S!A9", "#Data", "https://example.com/?q=4", "", "", "#Sum", ""} {
		if got := out.Sheets[0].Rows[i].Cells[0].Href; got != want {
			t.Errorf("row %d links %q, want %q", i, got, want)
		}
	}
	if sh.Rows[0].Cells[0].Href != "" {
		t.Error("the document read is changed")
	}
}
