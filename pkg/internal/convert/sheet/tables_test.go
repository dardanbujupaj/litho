package sheet

import "testing"

// TestFormula_TableReferences reads the parts and the columns of a table, from a
// cell of one of its rows and from beside it.
func TestFormula_TableReferences(t *testing.T) {
	t.Parallel()
	s := &Sheet{Name: "S"}
	// Sales is B2:E6: a header row, three rows and totals.
	for i, row := range [][]any{
		{"Item", "Price", "Units", "It's [a] #1"},
		{"a", 2.0, 10.0, 1.0},
		{"b", 3.0, 20.0, 2.0},
		{"c", 5.0, 30.0, 3.0},
		{"Total", 10.0, 60.0, 6.0},
	} {
		out := Row{Index: i + 1}
		for j, v := range row {
			switch v := v.(type) {
			case string:
				out.Cells = append(out.Cells, textCell(j+1, v, nil))
			case float64:
				out.Cells = append(out.Cells, numCell(j+1, v, nil))
			}
		}
		s.Rows = append(s.Rows, out)
	}
	s.Rows[1].Cells = append(s.Rows[1].Cells, numCell(9, 0, nil))
	doc := newDoc(s)
	doc.ExcelRules = true
	doc.Tables = []Table{
		{Name: "Sales", Area: Range{FirstRow: 1, FirstColumn: 1, LastRow: 5, LastColumn: 4}, Header: true, Totals: 1, Columns: []string{"Item", "Price", "Units", "It's [a] #1"}},
		{Name: "Bare", Area: Range{FirstRow: 2, FirstColumn: 2, LastRow: 4, LastColumn: 3}, Columns: []string{"Column1", " "}},
		{Name: "Short", Area: Range{FirstRow: 2, FirstColumn: 2, LastRow: 4, LastColumn: 3}, Header: true, Totals: 40, Columns: []string{"A", "B"}},
	}
	for _, tc := range []struct {
		row, col int
		formula  string
		want     string
	}{
		{3, 1, "[Price]*[Units]", "60"},
		{3, 1, "[@Price]", "3"},
		{3, 1, "[@[Price]]*[@Units]", "60"},
		{3, 1, "SUM([@[Price]:[Units]])", "23"},
		{3, 1, "SUM([@])", "25"},
		{3, 1, "SUM([Price])", "10"},
		{2, 9, "Sales[@Units]", "10"},
		{2, 9, "Sales[[#This Row],[Units]]", "10"},
		{2, 9, "sales[ units ]", "10"},
		{2, 9, "Sales[Units]", "10"},
		{0, 9, "Sales[@Units]", "#VALUE!"},
		{5, 1, "[@Units]", "#VALUE!"},
		{0, 9, "SUM(Sales[Units])", "60"},
		{0, 9, "SUM(sales[UNITS])", "60"},
		{0, 9, "SUM(Sales[[Price]:[Units]])", "70"},
		{0, 9, "SUM(Sales[[Units]:[Price]])", "70"},
		{0, 9, "SUM(Sales[ [#Data], [Price]:[Units] ])", "70"},
		{0, 9, "SUM(Sales[It''s '[a'] '#1])", "6"},
		{0, 9, "Sales[[#Totals],[Units]]", "60"},
		{0, 9, "Sales[[#Headers],[Units]]", "Units"},
		{0, 9, "SUM(Sales[[#All],[Units]])", "120"},
		{0, 9, "SUM(Sales[[#Data],[#Totals],[Units]])", "120"},
		{0, 9, "COUNTA(Sales[[#Headers],[#Data],[Units]])", "4"},
		{0, 9, "COUNTA(Sales[#All])", "20"},
		{0, 9, "COUNTA(Sales[#Headers])", "4"},
		{0, 9, "SUM(Sales[#Totals])", "76"},
		{0, 9, "ROWS(Sales)&COLUMNS(Sales[])", "34"},
		{0, 9, "SUMPRODUCT(Sales[Price]*Sales[Units])", "230"},
		{0, 9, "SUM(Bare[Column1])", "10"},
		{0, 9, "SUM(Bare[ ])", "60"},
		{0, 9, "SUM(Bare[#Headers])", "#REF!"},
		{0, 9, "SUM(Bare[#Totals])", "#REF!"},
		{0, 9, "SUM(Bare[#All])", "70"},
		{0, 9, "Sales[Color]", "refused"},
		{0, 9, "Other[Units]", "refused"},
		{0, 9, "[Units]", "refused"},
		{0, 9, "SUM(Short[A])", "refused"},
		{0, 9, "Sales[[#Headers],[#Totals],[Units]]", "refused"},
		{0, 9, "Sales[[Units]", "refused"},
		{0, 9, "Sales[Units", "refused"},
		{0, 9, "Sales[#Rows]", "refused"},
		{0, 9, "Sales[[Units],[Price]]", "refused"},
		{0, 9, "[1]S!A1", "refused"},
	} {
		e := newFormulaEval(t.Context(), doc)
		v, ok := e.eval(tc.formula, 0, tc.row, tc.col, 0, 0, 1, new(int))
		got := "refused"
		if ok {
			got = textOfValue(v.v)
		}
		if got != tc.want {
			t.Errorf("row %d column %d: %s = %s, want %s", tc.row, tc.col, tc.formula, got, tc.want)
		}
	}
}
