package sheet

import (
	"context"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestGrid_ExtendPrint finds how far the texts of the rows run past a column as
// the reach of each cell gives it, and measures one cell a row to do so. The
// sheets mix texts aligned each way, turned, wrapped and merged, texts formulas
// give, and cells that hold an empty text or none.
func TestGrid_ExtendPrint(t *testing.T) {
	const rows, cols = 20, 40
	aligns := []Alignment{
		{}, {Horizontal: HLeft}, {Horizontal: HCenter}, {Horizontal: HRight}, {Horizontal: HCenterContinuous}, {Horizontal: HFill},
		{Rotation: 30}, {Rotation: -45, Horizontal: HCenter}, {Rotation: 90}, {Wrap: true}, {Horizontal: HLeft, Indent: 20}, {Shrink: true},
	}
	styles := make([]*Style, len(aligns))
	for i, a := range aligns {
		styles[i] = &Style{Align: a}
	}
	fonts := committedFonts(t)
	rnd := rand.New(rand.NewPCG(3, 4))
	// past counts the texts found to run past the column, by the place of
	// their alignment, merged and computed those of a merge and a formula.
	past, merged, computed, blank := make([]int, len(aligns)), 0, 0, 0
	for range 400 {
		sh := &Sheet{Name: "S", DefaultColumnWidth: 20, DefaultRowHeight: 12, RightToLeft: rnd.IntN(4) == 0}
		place := map[[2]int]int{}
		for r := range rows {
			row := Row{Index: r, Hidden: rnd.IntN(8) == 0}
			for c := range cols {
				st := rnd.IntN(len(styles))
				place[[2]int{r, c}] = st
				switch rnd.IntN(12) {
				case 0, 1:
					row.Cells = append(row.Cells, textCell(c, strings.Repeat("text ", 1+rnd.IntN(12)), styles[st]))
				case 2:
					cell := textCell(c, "a text a formula gives", styles[st])
					cell.Formula = `"a text"&" a formula gives"`
					row.Cells = append(row.Cells, cell)
				case 3:
					row.Cells = append(row.Cells, numCell(c, 1, styles[st]))
				case 4:
					row.Cells = append(row.Cells, Cell{Column: c, Style: styles[st]})
				case 5:
					row.Cells = append(row.Cells, Cell{Column: c, Style: styles[st], Formula: `""`, EmptyText: true})
				case 6:
					row.Cells = append(row.Cells, textCell(c, "", styles[st]))
				}
			}
			sh.Rows = append(sh.Rows, row)
			if c := rnd.IntN(cols - 4); rnd.IntN(3) == 0 {
				sh.Merges = append(sh.Merges, Range{FirstRow: r, FirstColumn: c, LastRow: r, LastColumn: c + 1 + rnd.IntN(3)})
			}
		}
		sh.Columns = []Column{{First: 7, Last: 8, Hidden: true, Width: 20}}
		doc := newDoc(sh)
		doc.ExcelRules = rnd.IntN(2) == 0
		grid := func() *grid {
			g := newGrid(t.Context(), doc, sh)
			g.need = newBuilder(t.Context(), doc, fonts, office.Options{}).textNeed(g)
			return g
		}
		g, naive := grid(), grid()
		last := rnd.IntN(cols)
		want := last
		for r := range rows {
			for i := range sh.Rows[r].Cells {
				c := &sh.Rows[r].Cells[i]
				if sh.Rows[r].Hidden || c.Column > last || naive.colHidden(c.Column) || c.Value.Kind != Text {
					continue
				}
				end := naive.overflowEnd(r, c.Column, c)
				if want = max(want, end); end <= last {
					continue
				}
				past[place[[2]int{r, c.Column}]]++
				if _, ok := naive.merges[[2]int{r, c.Column}]; ok {
					merged++
				}
				if c.Formula != "" {
					computed++
				}
				if i+1 < len(sh.Rows[r].Cells) && sh.Rows[r].Cells[i+1].EmptyText && sh.Rows[r].Cells[i+1].Column <= last {
					blank++
				}
			}
		}
		if got := g.extendPrint(last, 0, rows-1); got != want {
			t.Fatalf("the texts up to column %d reach column %d, want %d", last, got, want)
		}
		if n := len(g.overflows); n > rows {
			t.Fatalf("%d cells measured, want one a row at most", n)
		}
	}
	t.Logf("texts past the column by alignment %v, of merges %d, of formulas %d, over an empty text %d", past, merged, computed, blank)
	for i, n := range past {
		a := aligns[i]
		// A text turned upright is as wide as its line is high, less than a
		// column here.
		if runs := !a.Wrap && !a.Shrink && a.Horizontal != HFill && a.Rotation != 90; runs && n == 0 {
			t.Errorf("no text aligned %+v runs past the column: the sheets do not test it", a)
		}
	}
	if merged == 0 || computed == 0 || blank == 0 {
		t.Errorf("texts past the column: %d of merges, %d of formulas, %d over an empty text, want some of each", merged, computed, blank)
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
