package sheet

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConditional_ManyFormats checks that a sheet of thousands of
// conditional formats applies the last one, over a range of its own.
func TestConditional_ManyFormats(t *testing.T) {
	t.Parallel()
	const n = 5000
	sh := &Sheet{Name: "S"}
	for r := range n {
		sh.Rows = append(sh.Rows, Row{Index: r, Cells: []Cell{numCell(0, 1, nil)}})
		st := &Style{Fill: Fill{Color: positiveBar}}
		if r == n-1 {
			st.Fill.Color = green
		}
		sh.Conditional = append(sh.Conditional, Conditional{Ranges: []Range{{FirstRow: r, LastRow: r}}, Rules: []Rule{{Kind: RuleCellIs, Operator: "equal", Values: []Value{{Kind: Number, Number: 1}}, Style: st}}})
	}
	g := newGrid(t.Context(), newDoc(sh), sh)
	if got := g.style(n-1, 0, g.cell(n-1, 0)).Fill.Color; got != green {
		t.Errorf("the last cell is filled %v, want %v", got, green)
	}
}

// TestConditional_ChargesItsRanges checks that a conditional format of many
// ranges is refused by the memory budget rather than indexed past it.
func TestConditional_ChargesItsRanges(t *testing.T) {
	t.Parallel()
	const n = 10_000
	sh := &Sheet{Name: "S", Conditional: []Conditional{{Ranges: make([]Range, n), Rules: []Rule{{Kind: RuleCellIs}}}}}
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: n * condRangeCost / 2})
	defer done()
	newConditions(ctx, newDoc(sh), sh)
	if !errors.Is(mem.Err(), limits.ErrMemoryBudget) {
		t.Errorf("%v, want the budget's refusal", mem.Err())
	}
}

// TestMeasurer_ChargesTheTextItKeeps checks that a long text is charged for
// as long as its shaped paragraph is kept, and given back for the next one.
func TestMeasurer_ChargesTheTextItKeeps(t *testing.T) {
	t.Parallel()
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	sh := &Sheet{Name: "S"}
	b := newBuilder(ctx, newDoc(sh), committedFonts(t), office.Options{})
	f := font{families: []string{"Carlito"}, size: 11}
	b.m.para(f, "a")
	before := mem.Held()
	b.m.para(f, strings.Repeat("a", longText))
	if held := mem.Held() - before; held < longText*keptRuneCost {
		t.Errorf("%d bytes held, want %d or more", held, longText*keptRuneCost)
	}
	b.m.para(f, "b")
	if held := mem.Held() - before; held != 0 {
		t.Errorf("%d bytes held for the text before", held)
	}
}

// TestConvert_ChargesTheColorsOfGradients checks that each cell filled with a
// gradient is charged its own list of the colors.
func TestConvert_ChargesTheColorsOfGradients(t *testing.T) {
	t.Parallel()
	const n, stops = 100, 1000
	peak := func(stops int) int64 {
		gr := &Gradient{}
		for i := range stops {
			gr.Stops = append(gr.Stops, GradientStop{Position: float64(i) / float64(stops-1)})
		}
		sh := &Sheet{Name: "S"}
		for r := range n {
			sh.Rows = append(sh.Rows, Row{Index: r, Cells: []Cell{numCell(0, 1, &Style{Fill: Fill{Gradient: gr}})}})
		}
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
		defer done()
		if _, err := Convert(ctx, newDoc(sh), committedFonts(t), office.Options{}); err != nil {
			t.Fatal(err)
		}
		return mem.Peak()
	}
	if more, want := peak(stops)-peak(2), int64(n*stops*stopCost/4); more < want {
		t.Errorf("%d colors cost %d bytes more on the first page, want %d or more", stops, more, want)
	}
}

// TestTraceArrows_ManyReferences checks that a trace draws the arrow of
// every reference of a formula that holds hundreds.
func TestTraceArrows_ManyReferences(t *testing.T) {
	t.Parallel()
	const n = 600
	var f strings.Builder
	f.WriteString("of:=0")
	for i := range n {
		fmt.Fprintf(&f, "+[.A%d]", 2*i+2)
	}
	sh := &Sheet{Name: "S", Traces: []Trace{{Kind: TracePrecedents}}, Rows: []Row{{Cells: []Cell{{Formula: f.String()}}}}}
	doc := newDoc(sh)
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	b := newBuilder(ctx, doc, committedFonts(t), office.Options{})
	g := newGrid(ctx, doc, sh)
	before := mem.Held()
	if got := len(b.traceArrows(g)); got != n {
		t.Errorf("%d arrows, want %d", got, n)
	}
	if held := mem.Held() - before; held < n*traceArrowCost {
		t.Errorf("%d bytes held, want %d or more", held, n*traceArrowCost)
	}
}

// TestUsedRange_ManyTexts checks that the text of a sheet's last row extends
// the print range after tens of thousands of others were measured.
func TestUsedRange_ManyTexts(t *testing.T) {
	t.Parallel()
	const n = 70_000
	sh := &Sheet{Name: "S", DefaultColumnWidth: 50}
	for r := range n {
		sh.Rows = append(sh.Rows, Row{Index: r, Cells: []Cell{textCell(0, "x", nil)}})
	}
	g := newGrid(t.Context(), newDoc(sh), sh)
	g.need = func(r, _ int, _ *Cell) float64 {
		if r == n-1 {
			return 120
		}
		return 10
	}
	if u, ok := g.usedRange(t.Context(), false); !ok || u.LastColumn != 2 {
		t.Errorf("used range %+v, want column 2 as the last", u)
	}
}

// TestConvert_TextOverManyColumns checks that a text crosses every narrow
// column it needs: on a page hundreds of columns wide the clip of the cell
// reaches the text's end.
func TestConvert_TextOverManyColumns(t *testing.T) {
	t.Parallel()
	sh := &Sheet{Name: "S", DefaultColumnWidth: 1, Page: a4(), Rows: []Row{{Cells: []Cell{textCell(0, strings.Repeat("word ", 7)+"end", nil), textCell(500, "z", nil)}}}}
	doc := newDoc(sh)
	b := newBuilder(t.Context(), doc, committedFonts(t), office.Options{})
	sp := b.planOf(t, 0, sh)
	pb := &pageBuilder{builder: b, g: sp.g, p: sp.pages[0]}
	rg := pb.layoutRegions()[0]
	c := sp.g.cell(0, 0)
	u := &unit{cell: c, st: sp.g.style(0, 0, c), w: sp.g.colWidth(0), h: sp.g.rowHeight(0)}
	_, x0, x1 := pb.textNode(rg, u)
	d, _ := pb.display(u, true)
	if d.textW < 300 || x1-x0 < d.textW {
		t.Errorf("the clip is %g points wide, want the text's %g", x1-x0, d.textW)
	}
}

// TestTurnedLines_Many checks that a turned cell sets every line of its
// text.
func TestTurnedLines_Many(t *testing.T) {
	t.Parallel()
	const n = 700
	doc := newDoc(&Sheet{Name: "S"})
	pb := &pageBuilder{builder: newBuilder(t.Context(), doc, committedFonts(t), office.Options{})}
	f := resolveFont(doc.Default.Font, Font{})
	d := &display{text: strings.Repeat("ab\n", n-1) + "ab", font: f}
	if got := len(pb.turnedLines(d, f, 0)); got != n {
		t.Errorf("Excel's rules set %d lines, want %d", got, n)
	}
	if got := len(pb.calcTurnBreak(d, f, 100)); got != n {
		t.Errorf("Calc's rules set %d lines, want %d", got, n)
	}
	// A word longer than its lines breaks into as many as it needs, the
	// whole of it set.
	d = &display{text: strings.Repeat("ab", 3000), font: f}
	lines := pb.calcTurnBreak(d, f, 20)
	var set strings.Builder
	for _, l := range lines {
		set.WriteString(l.text)
	}
	if len(lines) < 600 || set.String() != d.text {
		t.Errorf("%d lines hold %d characters, want %d", len(lines), set.Len(), len(d.text))
	}
}

// TestOptimalHeights_ManyCells checks that the last row of a sheet of tens of
// thousands of cells grows to its text as the first does.
func TestOptimalHeights_ManyCells(t *testing.T) {
	t.Parallel()
	const n = 70_000
	sh := &Sheet{Name: "S", DefaultColumnWidth: 50}
	for r := range n {
		sh.Rows = append(sh.Rows, Row{Index: r, Cells: []Cell{textCell(0, "x", nil)}})
	}
	sh.Rows[n-1].Cells[0] = textCell(0, "one\ntwo\nthree", nil)
	doc := newDoc(sh)
	b := newBuilder(t.Context(), doc, committedFonts(t), office.Options{})
	g := newGrid(t.Context(), doc, sh)
	b.heightsOf(t, g)
	if one, last := g.rowHeight(0), g.rowHeight(n-1); last < 2*one {
		t.Errorf("the last row is %g points tall, the first %g", last, one)
	}
}

// TestApplyFormulas_PastTheReads checks that a formula whose result the file
// holds prints it once the formulas have read [maxFormulaCells] cells, and
// that one without a result is computed all the same.
func TestApplyFormulas_PastTheReads(t *testing.T) {
	t.Parallel()
	sum := Cell{Column: 1, Formula: "SUM(A1:A2)", Value: Value{Kind: Number, Number: 40}}
	none := sum
	none.Column, none.NoResult, none.Value = 2, true, Value{}
	sh := column(numCell(0, 1, nil), numCell(0, 2, nil))
	sh.Rows[0].Cells = append(sh.Rows[0].Cells, sum, none)
	e := newFormulaEval(t.Context(), newDoc(sh))
	e.reads = maxFormulaCells + 1
	if v, ok := e.compute([3]int{0, 0, 1}); ok || v.v.Number != 40 {
		t.Errorf("the formula with a result gives %v, %t, want the file's 40", v.v, ok)
	}
	if v, ok := e.compute([3]int{0, 0, 2}); !ok || v.v.Number != 3 {
		t.Errorf("the formula without one gives %v, %t, want 3", v.v, ok)
	}
}

// TestConvert_SinglePagePastTheLongest checks that a sheet too tall for one
// page fails instead of leaving its last rows out, naming no setting.
func TestConvert_SinglePagePastTheLongest(t *testing.T) {
	t.Parallel()
	sh := &Sheet{Name: "S", DefaultRowHeight: 400, Rows: []Row{{Cells: []Cell{textCell(0, "a", nil)}}, {Index: 99, Cells: []Cell{textCell(0, "b", nil)}}}}
	opts := office.Options{SinglePageSheets: true, FittedLimit: 32767}
	_, err := Convert(t.Context(), newDoc(sh), committedFonts(t), opts)
	if !errors.Is(err, limits.ErrInputTooLarge) || limits.Field(err) != "" {
		t.Errorf("Convert = %v, want limits.ErrInputTooLarge without a field", err)
	}
	opts.FittedLimit = 0
	if out := convert(t, newDoc(sh), opts); len(out.Pages) != 1 || len(out.Warnings) != 0 {
		t.Errorf("%d pages, warnings %v, want one page", len(out.Pages), out.Warnings)
	}
}

// TestConvert_AWidePageIsRefusedByMemory checks that a single page of a
// style over millions of empty cells fails with the budget as it is drawn.
func TestConvert_AWidePageIsRefusedByMemory(t *testing.T) {
	t.Parallel()
	st := &Style{Fill: Fill{Color: green}}
	sh := &Sheet{Name: "S", DefaultRowHeight: 1, DefaultColumnWidth: 1, Columns: []Column{{Last: maxColumns - 1, Width: 1, Style: st}}, Rows: []Row{{Cells: []Cell{textCell(0, "a", nil)}}, {Index: 99_999, Cells: []Cell{textCell(maxColumns-1, "b", nil)}}}}
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
	defer done()
	_, err := Convert(ctx, newDoc(sh), committedFonts(t), office.Options{SinglePageSheets: true})
	if err == nil || limits.Field(mem.Err()) != "MaxConvertMemoryBytes" {
		t.Errorf("Convert = %v, the budget %v, want its refusal", err, mem.Err())
	}
}

// TestBandFill_TinyTiles checks that a background tiled past maxBandTiles is
// drawn with larger tiles over the whole band.
func TestBandFill_TinyTiles(t *testing.T) {
	t.Parallel()
	var tiles []typeset.Rect
	pic := &layout.Picture{Width: 1, Height: 1, Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		tiles = append(tiles, r)
		return nil
	}}
	bandFill(t.Context(), &BandFill{Picture: pic, Width: 0.1, Height: 0.1, Repeat: BandTile}, typeset.Rect{Width: 500, Height: 50})
	if len(tiles) == 0 || len(tiles) > maxBandTiles {
		t.Fatalf("%d tiles, want some, %d at most", len(tiles), maxBandTiles)
	}
	if last := tiles[len(tiles)-1]; last.X+last.Width < 500 || last.Y+last.Height < 50 {
		t.Errorf("the last tile stands at %+v, want the band covered", last)
	}
}
