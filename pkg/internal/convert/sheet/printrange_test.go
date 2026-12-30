package sheet

import (
	"context"
	"math/rand/v2"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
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

// TestGrid_AttrColumns stops at a run of columns formatted alike, whatever
// style holds the format, and keeps no text for each formatted cell.
func TestGrid_AttrColumns(t *testing.T) {
	const rows, cols = 500, 64
	fill := func(red float64) *Style { return &Style{Fill: Fill{Color: css.Color{R: red, A: 1}}} }
	sheet := func(style func(r, c int) *Style) *Sheet {
		sh := &Sheet{Name: "S", DefaultColumnWidth: 50, DefaultRowHeight: 12}
		for r := range rows {
			row := Row{Index: r}
			for c := range cols {
				if st := style(r, c); st != nil {
					row.Cells = append(row.Cells, Cell{Column: c, Style: st})
				}
			}
			sh.Rows = append(sh.Rows, row)
		}
		return sh
	}
	last := func(sh *Sheet) int {
		return newPlainGrid(context.Background(), newDoc(sh), sh).attrColumns(-1, cols-1)
	}
	a, b := fill(1), fill(1)
	alike := sheet(func(r, c int) *Style {
		if c%2 == 0 {
			return a
		}
		return b
	})
	if got := last(alike); got != 0 {
		t.Errorf("columns formatted alike by two styles end at %d, want 0", got)
	}
	other := fill(0.5)
	if got := last(sheet(func(r, c int) *Style {
		if r == rows/2 && c%10 == 0 {
			return other
		}
		return a
	})); got != cols-1 {
		t.Errorf("columns that differ in one row end at %d, want %d", got, cols-1)
	}
	if got := last(sheet(func(_, c int) *Style {
		if c > 2 && c < 6 {
			return nil
		}
		return a
	})); got != 2 {
		t.Errorf("a run of columns after three without a format ends at %d, want 2", got)
	}
	g := newPlainGrid(context.Background(), newDoc(alike), alike)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	g.attrColumns(-1, cols-1)
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Errorf("%d bytes allocated for %d cells formatted alike, want 1 MB at most", n, rows*cols)
	}
}
