package sheet

import (
	"context"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestRangeSet_HoldsWhatItsRangesHold checks that a set of many ranges,
// overlapping, apart and of single cells, holds each cell one of them holds,
// and returns each cell of a row once.
func TestRangeSet_HoldsWhatItsRangesHold(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(1, 2))
	for n := range 60 {
		var ranges []Range
		for range n {
			r, c := rnd.IntN(40), rnd.IntN(20)
			ranges = append(ranges, Range{FirstRow: r, FirstColumn: c, LastRow: r + rnd.IntN(6), LastColumn: c + rnd.IntN(6)})
		}
		s := newRangeSet(ranges)
		for r := range 50 {
			row := &Row{Index: r}
			want := 0
			for c := range 30 {
				row.Cells = append(row.Cells, Cell{Column: c})
				held := false
				for _, rg := range ranges {
					held = held || inRange(rg, [2]int{r, c})
				}
				if held {
					want++
				}
				if got := s.contains(r, c); got != held {
					t.Fatalf("%d ranges: row %d, column %d: %t, want %t", n, r, c, got, held)
				}
			}
			got := 0
			for range s.cells(t.Context(), row) {
				got++
			}
			if got != want {
				t.Fatalf("%d ranges: row %d holds %d cells, want %d", n, r, got, want)
			}
		}
	}
}

// TestRangeSet_StopsOnCancel checks that no cell comes once the context ends.
func TestRangeSet_StopsOnCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	sh := &Sheet{Rows: []Row{{Cells: []Cell{{Formula: "=1", Value: Value{Kind: Number}}}}}}
	if RangeFormulas(ctx, sh, []Range{{}}) || len(RangeNumbers(ctx, sh, []Range{{}})) != 0 {
		t.Error("a cancelled context still reads the cells")
	}
}

// TestRowIndex_FindsWhatHoldsTheRow checks the ranges an index finds for a row
// against each range's own rows, and that ranges the row is not in cost no
// time: a sheet of a rule for each cell tries each rule once.
func TestRowIndex_FindsWhatHoldsTheRow(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(3, 4))
	for n := range 80 {
		ranges := make([]Range, n)
		for i := range ranges {
			first := rnd.IntN(60)
			ranges[i] = Range{FirstRow: first, LastRow: first + rnd.IntN(30)*rnd.IntN(2)}
		}
		x := newRowIndex(n, func(i int) Range { return ranges[i] })
		for r := range 100 {
			var got, want []int
			x.holding(r, func(at int) bool { got = append(got, at); return true })
			for i, rg := range ranges {
				if rg.FirstRow <= r && r <= rg.LastRow {
					want = append(want, i)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("%d ranges, row %d: %v, want %v", n, r, got, want)
			}
		}
	}

	const rows = 5000
	sh := &Sheet{Name: "S"}
	style := &Style{Fill: Fill{Color: css.Color{R: 1, A: 1}}}
	for r := range rows {
		sh.Rows = append(sh.Rows, Row{Index: r, Cells: []Cell{{Value: Value{Kind: Number, Number: 1}}}})
		sh.Conditional = append(sh.Conditional, Conditional{Ranges: []Range{{FirstRow: r, LastRow: r}}, Rules: []Rule{
			{Kind: RuleCellIs, Operator: "equal", Values: []Value{{Kind: Number, Number: 1}}},
			{Kind: RuleCellIs, Operator: "equal", Values: []Value{{Kind: Number, Number: 1}}, Style: style},
		}})
	}
	sh.Conditional = append(sh.Conditional, Conditional{Ranges: []Range{{LastRow: rows}}, Rules: []Rule{{Kind: RuleBlanks, Style: style}}})
	doc := &Document{Sheets: []*Sheet{sh}}
	cs := newConditions(t.Context(), doc, sh)
	g := &grid{ctx: t.Context(), doc: doc, sh: sh, cond: cs}
	for r := range rows {
		if res := cs.evaluate(g, r, 0, &sh.Rows[r].Cells[0]); res == nil || res.style != style {
			t.Fatalf("row %d: %+v", r, res)
		}
	}
	if cs.steps != 2*rows {
		t.Errorf("%d rules tried on %d cells, want 2 each", cs.steps, rows)
	}
}

// TestConditions_TryTheRulesOfTheColumn tries a rule of one column on the
// cells of that column alone, in every row, and in the order of the rules
// where several hold a cell.
func TestConditions_TryTheRulesOfTheColumn(t *testing.T) {
	t.Parallel()
	const rows, cols = 50, 200
	sh := &Sheet{Name: "S"}
	holds := []Rule{{Kind: RuleCellIs, Operator: "equal", Values: []Value{{Kind: Number, Number: 1}}, Style: &Style{}}}
	wide := &Style{Fill: Fill{Color: css.Color{R: 1, A: 1}}}
	for c := range cols {
		// The rules of the columns come in no order of theirs.
		at := (c * 37) % cols
		sh.Conditional = append(sh.Conditional, Conditional{Ranges: []Range{{FirstColumn: at, LastRow: rows - 1, LastColumn: at}}, Rules: slices.Clone(holds)})
	}
	// From row 25 on, a rule of the first ten columns goes first.
	sh.Conditional = append(sh.Conditional, Conditional{Ranges: []Range{{FirstRow: 25, LastRow: rows - 1, LastColumn: 9}}, Rules: []Rule{{Kind: RuleNoBlanks, Style: wide, Priority: 1}}})
	cell := Cell{Value: Value{Kind: Number, Number: 1}}
	doc := &Document{Sheets: []*Sheet{sh}}
	cs := newConditions(t.Context(), doc, sh)
	g := &grid{ctx: t.Context(), doc: doc, sh: sh, cond: cs}
	for r := range rows {
		for c := range cols {
			res := cs.evaluate(g, r, c, &cell)
			if res == nil || (res.style == wide) != (r >= 25 && c < 10) {
				t.Fatalf("row %d, column %d: %+v", r, c, res)
			}
		}
	}
	if want := rows*cols + 25*10; cs.steps != want {
		t.Errorf("%d rules tried on %d cells, want %d", cs.steps, rows*cols, want)
	}
}

func BenchmarkConditions(b *testing.B) {
	const rows, cols = 200, 300
	for _, shape := range []string{"columns", "whole"} {
		b.Run(shape, func(b *testing.B) {
			sh := &Sheet{Name: "S"}
			for c := range cols {
				rg := Range{FirstColumn: c, LastRow: rows - 1, LastColumn: c}
				if shape == "whole" {
					rg = Range{LastRow: rows - 1, LastColumn: cols - 1}
				}
				sh.Conditional = append(sh.Conditional, Conditional{Ranges: []Range{rg}, Rules: []Rule{{Kind: RuleBlanks, Style: &Style{}}}})
			}
			doc := &Document{Sheets: []*Sheet{sh}}
			g := &grid{ctx: b.Context(), doc: doc, sh: sh}
			cell := Cell{Value: Value{Kind: Number, Number: 1}}
			for b.Loop() {
				g.cond = newConditions(b.Context(), doc, sh)
				for r := range rows {
					for c := range cols {
						g.cond.evaluate(g, r, c, &cell)
					}
				}
			}
		})
	}
}
