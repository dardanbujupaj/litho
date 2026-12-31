package xlsx

import (
	"context"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/text"
)

// TestEachAreaCell checks that the cells and rows an area lacks join those of
// the sheet, in order and each once, and that those it holds are kept.
func TestEachAreaCell(t *testing.T) {
	cells := func(cols ...int) []sheet.Cell {
		var out []sheet.Cell
		for _, c := range cols {
			out = append(out, sheet.Cell{Column: c, Value: sheet.Value{Kind: sheet.Number, Number: float64(c)}})
		}
		return out
	}
	w := &sheetReader{r: &reader{ctx: context.Background()}, sh: &sheet.Sheet{Rows: []sheet.Row{{Index: 1, Cells: cells(0, 2, 7)}, {Index: 3, Cells: cells(5)}, {Index: 9, Cells: cells(1)}}}, rowAt: map[int]int{1: 0, 3: 1, 9: 2}}
	var visited [][2]int
	w.eachAreaCell(sheet.Range{FirstRow: 1, LastRow: 4, FirstColumn: 1, LastColumn: 3}, func(c *sheet.Cell, row, col int) {
		if c.Column != col {
			t.Errorf("row %d: cell of column %d given as %d", row, c.Column, col)
		}
		visited = append(visited, [2]int{row, col})
	})
	if len(visited) != 12 || !slices.IsSortedFunc(visited, func(a, b [2]int) int { return slices.Compare(a[:], b[:]) }) {
		t.Errorf("visited %v, want the twelve cells in reading order", visited)
	}
	want := map[int][]int{1: {0, 1, 2, 3, 7}, 2: {1, 2, 3}, 3: {1, 2, 3, 5}, 4: {1, 2, 3}, 9: {1}}
	last := -1
	for i, row := range w.sh.Rows {
		if row.Index <= last || w.rowAt[row.Index] != i {
			t.Errorf("row %d stands at %d, indexed at %d", row.Index, i, w.rowAt[row.Index])
		}
		last = row.Index
		var cols []int
		for _, c := range row.Cells {
			cols = append(cols, c.Column)
			if c.Value.Kind == sheet.Number && c.Value.Number != float64(c.Column) {
				t.Errorf("row %d: column %d holds %v", row.Index, c.Column, c.Value.Number)
			}
		}
		if !slices.Equal(cols, want[row.Index]) {
			t.Errorf("row %d holds the columns %v, want %v", row.Index, cols, want[row.Index])
		}
	}
	if len(w.sh.Rows) != len(want) {
		t.Errorf("%d rows, want %d", len(w.sh.Rows), len(want))
	}
}

// TestFillCells_Room checks that the cells added to a row stop at the room
// left, a cell of its own style taking none.
func TestFillCells_Room(t *testing.T) {
	row := sheet.Row{Cells: []sheet.Cell{{Column: 1, Style: &sheet.Style{}}, {Column: 9}}}
	end, unstyled := fillCells(&row, 0, 9, 2)
	if end != 3 || unstyled != 2 || len(row.Cells) != 4 || row.Cells[2].Column != 2 || row.Cells[3].Column != 9 {
		t.Errorf("stopped at column %d after %d cells: %+v", end, unstyled, row.Cells)
	}
}

// TestStyle_MissingIsShared checks that the cells of styles the workbook lacks
// share one style, that of its first format.
func TestStyle_MissingIsShared(t *testing.T) {
	doc, _ := readBytes(t, oneSheet(t, `<sheetData><row r="1"><c r="A1" s="0"><v>1</v></c><c r="B1" s="5000"><v>1</v></c><c r="C1" s="-7"><v>1</v></c></row></sheetData>`))
	c := doc.Sheets[0].Rows[0].Cells
	if len(c) != 3 || c[0].Style != c[1].Style || c[1].Style != c[2].Style {
		t.Errorf("cells %+v, want one style", c)
	}
}

// TestSheetData_RowListedAgain checks that the cells of a row the file lists
// several times are merged, the first record of each kept.
func TestSheetData_RowListedAgain(t *testing.T) {
	doc, _ := readBytes(t, oneSheet(t, `<sheetData><row r="1"><c r="C1"><v>3</v></c></row><row r="2"><c r="A2"><v>9</v></c></row><row r="1"><c r="A1"><v>1</v></c><c r="C1"><v>4</v></c></row><row r="1"><c r="B1"><v>2</v></c><c r="A1"><v>5</v></c></row></sheetData>`))
	rows := doc.Sheets[0].Rows
	if len(rows) != 2 || len(rows[0].Cells) != 3 {
		t.Fatalf("rows %+v, want two, three cells in the first", rows)
	}
	for i, c := range rows[0].Cells {
		if c.Column != i || c.Value.Number != float64(i+1) {
			t.Errorf("cell %d: column %d holds %v", i, c.Column, c.Value.Number)
		}
	}
}

// TestUnderlineReader checks the run each glyph's characters are found in, and
// that characters the paragraph has no more of are looked for once.
func TestUnderlineReader(t *testing.T) {
	p := &shapePara{runs: []text.Run{{Text: "ab"}, {}, {Text: "cd"}, {Text: "ef"}}, under: []bool{false, true, true}}
	u := &underlineReader{p: p, src: p.text()}
	for _, tc := range []struct {
		text string
		run  int
		ok   bool
	}{{"a", -1, true}, {"b", -1, true}, {"?", 0, false}, {"c", 2, true}, {"a", 0, false}, {"d", 2, true}, {"?", 0, false}, {"f", -1, true}} {
		if run, ok := u.next(tc.text); run != tc.run || ok != tc.ok {
			t.Errorf("%q: run %d, %v, want %d, %v", tc.text, run, ok, tc.run, tc.ok)
		}
	}
	if len(u.absent) != 2 {
		t.Errorf("%d characters remembered as absent, want 2", len(u.absent))
	}
}
