package sheet

import (
	"math/rand/v2"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestUnits_LeavesOutWhatDrawsNothing checks that the page builder visits every
// cell the file holds, every one a style, a merge or a conditional format may
// paint, and no other: a page of thousands of empty rows and columns costs what
// it draws.
func TestUnits_LeavesOutWhatDrawsNothing(t *testing.T) {
	t.Parallel()
	const rows, cols = 24, 24
	filled := &Style{Fill: Fill{Color: css.Color{R: 1, A: 1}}}
	plain := &Style{Format: "0.00"}
	rnd := rand.New(rand.NewPCG(5, 6))
	styles := []*Style{nil, nil, nil, plain, filled}
	left := 0
	for range 200 {
		sh := &Sheet{Name: "S"}
		for c := range cols {
			sh.Columns = append(sh.Columns, Column{First: c, Last: c, Width: 10, Style: styles[rnd.IntN(len(styles))], Hidden: rnd.IntN(8) == 0})
		}
		for r := range rows {
			if rnd.IntN(3) == 0 {
				continue
			}
			row := Row{Index: r, Hidden: rnd.IntN(8) == 0, Style: styles[rnd.IntN(len(styles))]}
			for c := range cols {
				if rnd.IntN(5) == 0 {
					row.Cells = append(row.Cells, Cell{Column: c, Style: styles[rnd.IntN(len(styles))]})
				}
			}
			sh.Rows = append(sh.Rows, row)
		}
		at := func() Range {
			r, c := rnd.IntN(rows), rnd.IntN(cols)
			return Range{FirstRow: r, FirstColumn: c, LastRow: r + rnd.IntN(4), LastColumn: c + rnd.IntN(4)}
		}
		for range rnd.IntN(3) {
			sh.Merges = append(sh.Merges, at())
			sh.Conditional = append(sh.Conditional, Conditional{Ranges: []Range{at()}, Rules: []Rule{{Kind: RuleBlanks, Style: filled}}})
		}
		b := newBuilder(t.Context(), newDoc(sh), nil, office.Options{})
		g := newGrid(t.Context(), b.doc, sh)
		pb := &pageBuilder{builder: b, g: g}
		rg := &region{rows: band{first: 3, last: rows - 2}, cols: band{first: 2, last: cols - 3}}
		visited, last := map[[2]int]bool{}, [2]int{-1, -1}
		pb.units(rg, func() bool { return true }, func(u *unit) {
			k := [2]int{u.r, u.c}
			if visited[k] {
				t.Fatalf("the cell %v is visited twice", k)
			}
			if visited[k] = true; !u.merged {
				if k[0] < last[0] || k[0] == last[0] && k[1] <= last[1] {
					t.Fatalf("the cell %v follows %v", k, last)
				}
				last = k
			}
		})
		for r := rg.rows.first; r <= rg.rows.last; r++ {
			for c := rg.cols.first; c <= rg.cols.last; c++ {
				if visited[[2]int{r, c}] || g.rowHidden(r) || g.colHidden(c) {
					continue
				}
				if tl, covered := g.covers.covering(r, c); covered {
					inside := tl[0] >= rg.rows.first && tl[1] >= rg.cols.first
					if !visited[tl] && !(inside && (g.rowHidden(tl[0]) || g.colHidden(tl[1]))) {
						t.Fatalf("the merge at %v is left out", tl)
					}
					continue
				}
				left++
				if cell := g.cell(r, c); cell != nil || visible(g.style(r, c, nil)) {
					t.Fatalf("the cell %d, %d is left out", r, c)
				}
			}
		}
	}
	if left == 0 {
		t.Error("no cell is left out")
	}
}
