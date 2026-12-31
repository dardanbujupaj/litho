package sheet

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// TestMergeTooLarge locks the bound on the cells of one merge: a merge of
// maxMergeCells cells is kept, one cell more is not, and the whole grid,
// whose 2^34 cells wrap a 32-bit product to 0, is not either.
func TestMergeTooLarge(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		m    Range
		want bool
	}{
		{"a title across eight columns", Range{FirstRow: 0, LastRow: 0, FirstColumn: 0, LastColumn: 7}, false},
		{"exactly the bound", Range{FirstRow: 0, LastRow: 255, FirstColumn: 0, LastColumn: 255}, false},
		{"one row past the bound", Range{FirstRow: 0, LastRow: 256, FirstColumn: 0, LastColumn: 255}, true},
		{"one column of every row", Range{FirstRow: 0, LastRow: maxRows - 1, FirstColumn: 3, LastColumn: 3}, true},
		{"the whole grid", Range{FirstRow: 0, LastRow: maxRows - 1, FirstColumn: 0, LastColumn: maxColumns - 1}, true},
	} {
		if got := mergeTooLarge(tc.m); got != tc.want {
			t.Errorf("%s: mergeTooLarge = %t, want %t", tc.name, got, tc.want)
		}
	}
}

// TestConvert_ReportsAMergePastItsBound checks that a merge over the whole
// grid prints over the cells the sheet holds, on one page, covering them, and
// that the conversion says so once for the sheet, however many such merges
// the sheet holds.
func TestConvert_ReportsAMergePastItsBound(t *testing.T) {
	t.Parallel()
	whole := Range{FirstRow: 0, LastRow: maxRows - 1, FirstColumn: 0, LastColumn: maxColumns - 1}
	sh := &Sheet{
		Name:   "Data",
		Rows:   []Row{{Index: 0, Cells: []Cell{textCell(0, "merged", nil), textCell(1, "beside", nil)}}},
		Merges: []Range{whole, whole},
	}
	out := convert(t, newDoc(sh), office.Options{})
	if len(out.Pages) != 1 {
		t.Fatalf("%d pages, want 1", len(out.Pages))
	}
	find(t, out.Pages[0], "merged")
	if slices.Contains(texts(out.Pages[0]), "beside") {
		t.Error("a cell the merge covers is drawn")
	}
	n := 0
	for _, w := range out.Warnings {
		if w.Code == warn.LimitReached && strings.Contains(w.Message, "merges more than") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d warnings of a merge past its bound, want 1: %+v", n, out.Warnings)
	}
}

// TestNewGrid_ChargesItsMerges checks that merges cost what their index holds:
// two thousand bands of three rows over every column, which cover a hundred
// million cells, fit a budget of 4 MiB, and a hundred thousand merges do not.
func TestNewGrid_ChargesItsMerges(t *testing.T) {
	sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "x", nil)}}}}
	for i := range 100_000 {
		sh.Merges = append(sh.Merges, Range{FirstRow: 3 * i, LastRow: 3*i + 2, FirstColumn: 0, LastColumn: maxColumns - 1})
	}
	for _, tc := range []struct {
		merges int
		err    error
	}{{2000, nil}, {100_000, limits.ErrMemoryBudget}} {
		sh.Merges = sh.Merges[:tc.merges:cap(sh.Merges)]
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
		g := newGrid(ctx, newDoc(sh), sh)
		done()
		if !errors.Is(mem.Err(), tc.err) {
			t.Errorf("%d merges: budget %v, want %v", tc.merges, mem.Err(), tc.err)
		}
		if at, ok := g.covers.covering(5999, 700); tc.err == nil && (!ok || at != [2]int{5997, 0}) {
			t.Errorf("the last band covers its last row from %v, %t", at, ok)
		}
		sh.Merges = sh.Merges[:cap(sh.Merges)]
	}
}

// TestMergeIndex compares the index of merges that cross, hold and repeat one
// another with a map of the cells they cover, filled one merge after another.
func TestMergeIndex(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		const side = 14
		var ms []Range
		for range 1 + rnd.IntN(12) {
			r, c := rnd.IntN(side), rnd.IntN(side)
			ms = append(ms, Range{FirstRow: r, FirstColumn: c, LastRow: r + rnd.IntN(side-r), LastColumn: c + rnd.IntN(side-c)})
		}
		covered := map[[2]int][2]int{}
		for _, m := range ms {
			first := [2]int{m.FirstRow, m.FirstColumn}
			if _, ok := covered[first]; ok {
				continue
			}
			for r := m.FirstRow; r <= m.LastRow; r++ {
				for c := m.FirstColumn; c <= m.LastColumn; c++ {
					if at := [2]int{r, c}; at != first {
						covered[at] = first
					}
				}
			}
		}
		x := newMergeIndex(t.Context(), ms)
		for r := range side + 1 {
			for c := range side + 1 {
				got, ok := x.covering(r, c)
				if want, covers := covered[[2]int{r, c}]; ok != covers || ok && got != want {
					t.Fatalf("merges %v: %d, %d is covered by %v, %t; want %v, %t", ms, r, c, got, ok, want, covers)
				}
			}
		}
	}
}
