package sheet

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// TestUsedRange_Overflow locks how far a text cell extends the printed
// range into the empty columns right of it, the text needing 300 points
// in 64-point columns: four more columns left aligned, two when centred,
// none when right aligned, none past a cell holding a value (the value
// ending the range), none on a
// page of the sheet's content.
func TestUsedRange_Overflow(t *testing.T) {
	tests := []struct {
		name   string
		align  HAlign
		next   bool
		single bool
		want   int
	}{
		{"left", HGeneral, false, false, 6},
		{"centred", HCenter, false, false, 4},
		{"right", HRight, false, false, 2},
		{"stopped by a value", HLeft, true, false, 4},
		{"one page of content", HLeft, false, true, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cells := []Cell{numCell(0, 1, nil), textCell(2, "long", &Style{Align: Alignment{Horizontal: tc.align}})}
			if tc.next {
				cells = append(cells, numCell(4, 2, nil))
			}
			sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: cells}}}
			g := newGrid(t.Context(), newDoc(sh), sh)
			g.need = func(r, c int, cell *Cell) float64 {
				if cell.Value.Kind == Text {
					return 300
				}
				return 0
			}
			u, ok := g.usedRange(t.Context(), tc.single)
			if !ok || u.LastColumn != tc.want {
				t.Errorf("used range %+v, want last column %d", u, tc.want)
			}
		})
	}
	if w := textWidthCache(10986.6); !near(w, 3122.28, 0.01) {
		t.Errorf("a 10,986.6-point text caches as %v points", w)
	}
}

// TestUsedRange_TurnedOverflow locks how far an unwrapped turned text
// extends the printed range under Calc's rules: by the width of its
// upright box, 206 points of text in 85.07-point columns reaching two
// more columns at 15 degrees, one at 45, none at 75; half the room missed
// when centred, none when aligned at the end; none under Excel's rules.
func TestUsedRange_TurnedOverflow(t *testing.T) {
	const long = "Alpha beta gamma delta epsilon zeta eta theta"
	for _, tc := range []struct {
		name  string
		align Alignment
		excel bool
		want  int
	}{
		{"15 general", Alignment{Rotation: 15}, false, 3},
		{"45 start", Alignment{Rotation: 45, Horizontal: HLeft}, false, 2},
		{"75 start", Alignment{Rotation: 75, Horizontal: HLeft}, false, 1},
		{"345 start", Alignment{Rotation: -15, Horizontal: HLeft}, false, 3},
		{"30 centre", Alignment{Rotation: 30, Horizontal: HCenter}, false, 2},
		{"30 end", Alignment{Rotation: 30, Horizontal: HRight}, false, 1},
		{"15 Excel", Alignment{Rotation: 15}, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sh := &Sheet{Name: "S", DefaultColumnWidth: 85.07, Rows: []Row{{Index: 0, Height: 85.07, CustomHeight: true, Cells: []Cell{
				numCell(0, 1, nil), textCell(1, long, &Style{Align: tc.align}),
			}}}}
			doc := newDoc(sh)
			doc.ExcelRules = tc.excel
			b := newBuilder(t.Context(), doc, pinnedFonts(t), office.Options{})
			g := newGrid(t.Context(), doc, sh)
			g.need = b.textNeed(g)
			if u, ok := g.usedRange(t.Context(), false); !ok || u.LastColumn != tc.want {
				t.Errorf("used range %+v, want last column %d", u, tc.want)
			}
		})
	}
}

// TestConvert_OverflowPages locks the pages of a text overflowing past
// a page's columns: the pages it reaches print, and the cells a page of
// them shows are the text's.
func TestConvert_OverflowPages(t *testing.T) {
	long := strings.Repeat("overflow ", 120)
	sh := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, long, nil)}}}}
	out := convert(t, newDoc(sh), office.Options{})
	if len(out.Pages) < 2 {
		t.Fatalf("%d pages, want the text's", len(out.Pages))
	}
	if rs := runs(out.Pages[1]); len(rs) == 0 {
		t.Error("the second page shows no text")
	}
}

// TestConvert_ExcelShowsTheFirst1024Characters locks Excel's cut of a
// cell's text that does not wrap to its first 1,024 characters, whose
// overflow decides the pages printed; Calc keeps the whole text.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/cell-value.xlsx prints the first 1,024 of the
//     2,507 characters of its C3 on 11 pages.
func TestConvert_ExcelShowsTheFirst1024Characters(t *testing.T) {
	long := strings.Repeat("abcdefghij ", 200)
	for _, excel := range []bool{true, false} {
		doc := newDoc(&Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, long, nil)}}}})
		doc.ExcelRules = excel
		out := convert(t, doc, office.Options{})
		want := len(long)
		if excel {
			want = 1024
		}
		got := 0
		for _, r := range runs(out.Pages[0]) {
			got = max(got, utf8.RuneCountInString(r.text))
		}
		if got != want {
			t.Errorf("excel %v: %d characters written, want %d", excel, got, want)
		}
	}
}

// TestEmptyRun compares the columns text runs over at once with those found
// one by one: the hidden columns beside c, up to one that prints, holds
// content or is part of a merge.
func TestEmptyRun(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		sh := &Sheet{DefaultColumnWidth: 10, DefaultRowHeight: 10, Rows: []Row{{Index: 0}}}
		const columns = 24
		hidden := [columns]bool{}
		for c := range columns {
			if hidden[c] = rnd.IntN(5) > 0; hidden[c] || rnd.IntN(2) == 0 {
				sh.Columns = append(sh.Columns, Column{First: c, Last: c, Width: 10, Hidden: hidden[c]})
			}
			switch rnd.IntN(12) {
			case 0:
				sh.Rows[0].Cells = append(sh.Rows[0].Cells, textCell(c, "x", nil))
			case 1:
				sh.Rows[0].Cells = append(sh.Rows[0].Cells, Cell{Column: c, Style: &Style{}})
			}
		}
		if rnd.IntN(2) == 0 {
			c := rnd.IntN(columns - 3)
			sh.Merges = []Range{{FirstRow: 0, LastRow: rnd.IntN(2), FirstColumn: c, LastColumn: c + 1 + rnd.IntN(2)}}
		}
		b := &pageBuilder{builder: &builder{}, g: newPlainGrid(t.Context(), newDoc(sh), sh)}
		for c := range columns {
			for _, step := range []int{1, -1} {
				want := c
				for hidden[c] {
					next := want + step
					if next < 0 || next >= columns || !hidden[next] || !b.emptyAt(0, next) {
						break
					}
					want = next
				}
				if got := b.g.emptyRun(0, c, step); got != want {
					t.Fatalf("from column %d by %d: %d, want %d; hidden %v, cells %+v, merges %v", c, step, got, want, hidden, sh.Rows[0].Cells, sh.Merges)
				}
			}
		}
	}
}

// TestOverflowEnd_HiddenColumns follows rows of long text beside 16,000
// hidden columns, which the text runs over up to the value after them, in a
// time that does not grow with those columns.
func TestOverflowEnd_HiddenColumns(t *testing.T) {
	const rows, last = 3_000, 16_001
	sh := &Sheet{Name: "S", DefaultColumnWidth: 40, DefaultRowHeight: 12}
	sh.Columns = []Column{{First: 1, Last: last - 1, Width: 40, Hidden: true}}
	for i := range rows {
		sh.Rows = append(sh.Rows, Row{Index: i, Cells: []Cell{textCell(0, "long text running over", nil), {Column: last, Value: Value{Kind: Number, Number: 1}}}})
	}
	g := newPlainGrid(t.Context(), newDoc(sh), sh)
	g.need = func(int, int, *Cell) float64 { return 60 }
	start := time.Now()
	for i := range rows {
		if end := g.overflowEnd(i, 0, &sh.Rows[i].Cells[0]); end != last-1 {
			t.Fatalf("row %d reaches column %d, want %d", i, end, last-1)
		}
	}
	if d := time.Since(start); d > testlimit.Duration(100*time.Millisecond) {
		t.Errorf("took %v", d)
	}
}
