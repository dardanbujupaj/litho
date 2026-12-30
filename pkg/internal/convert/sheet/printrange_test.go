package sheet

import (
	"context"
	"math/rand/v2"
	"testing"
)

// TestGrid_ExtendPrint finds how far the texts of the rows run past a column as
// the reach of each cell gives it, and measures one cell a row to do so.
func TestGrid_ExtendPrint(t *testing.T) {
	const rows, cols = 20, 40
	rnd := rand.New(rand.NewPCG(3, 4))
	for range 200 {
		sh := &Sheet{Name: "S", DefaultColumnWidth: 50, DefaultRowHeight: 12}
		for r := range rows {
			row := Row{Index: r, Hidden: rnd.IntN(8) == 0}
			for c := range cols {
				switch rnd.IntN(6) {
				case 0, 1:
					row.Cells = append(row.Cells, textCell(c, "text", nil))
				case 2:
					row.Cells = append(row.Cells, numCell(c, 1, nil))
				case 3:
					row.Cells = append(row.Cells, Cell{Column: c, Style: &Style{}})
				}
			}
			sh.Rows = append(sh.Rows, row)
		}
		sh.Columns = []Column{{First: 7, Last: 8, Hidden: true, Width: 50}}
		width := float64(rnd.IntN(400))
		grid := func() *grid {
			g := newPlainGrid(context.Background(), newDoc(sh), sh)
			g.need = func(int, int, *Cell) float64 { return width }
			return g
		}
		g, naive := grid(), grid()
		last := rnd.IntN(cols)
		want := last
		for r := range rows {
			for i := range sh.Rows[r].Cells {
				if c := &sh.Rows[r].Cells[i]; !sh.Rows[r].Hidden && c.Column <= last && !naive.colHidden(c.Column) && c.Value.Kind == Text {
					want = max(want, naive.overflowEnd(r, c.Column, c))
				}
			}
		}
		if got := g.extendPrint(last, 0, rows-1); got != want {
			t.Fatalf("texts of %v points up to column %d reach column %d, want %d", width, last, got, want)
		}
		if n := len(g.overflows); n > rows {
			t.Fatalf("%d cells measured, want one a row at most", n)
		}
	}
}
