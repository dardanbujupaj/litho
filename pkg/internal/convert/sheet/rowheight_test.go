package sheet

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/text"
)

// TestOptimalHeights_FallbackFaces locks the optimal height of a row
// whose text of two scripts falls back to a taller face: Chinese text and
// a digit in Liberation Sans, which Calc's edit engine lays out, take
// Noto Sans CJK's line, 21 screen pixels with the padding, where a Latin
// row keeps the sheet's 12.78 points.
func TestOptimalHeights_FallbackFaces(t *testing.T) {
	mixed := textCell(0, "缩进0", nil)
	mixed.Runs = []Run{{Text: "缩进"}, {Text: "0"}}
	sh := &Sheet{Name: "S", Rows: []Row{
		{Index: 0, Cells: []Cell{textCell(0, "Indent", nil)}},
		{Index: 1, Cells: []Cell{mixed}},
	}}
	doc := newDoc(sh)
	b := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{})
	g := newGrid(t.Context(), doc, sh)
	b.heightsOf(t, g)
	if h := g.layoutRowHeight(0); !near(h, 12.78, 1e-9) {
		t.Errorf("Latin row %v, want 12.78", h)
	}
	if h := g.layoutRowHeight(1); !near(h, 15.65, 0.01) {
		t.Errorf("Chinese row %v, want 15.65", h)
	}
}

// TestOptimalHeights_ExcelRules locks the rows of a book laid out by
// Excel's rules: a row keeps its stored height whatever its text needs, a
// row without one keeps the sheet's default for taller text and grows a
// default row a line for wrapped text, unless that text is top-aligned.
func TestOptimalHeights_ExcelRules(t *testing.T) {
	big := &Style{Font: Font{Size: 30}}
	sh := &Sheet{Name: "S", DefaultRowHeight: 14.52, Rows: []Row{
		{Index: 0, Cells: []Cell{textCell(0, "Tall", big)}},
		{Index: 1, Height: 5.76, Cells: []Cell{textCell(0, "Short", nil)}},
		{Index: 2, Cells: []Cell{textCell(0, "one two three four five six seven eight", &Style{Align: Alignment{Wrap: true}})}},
	}}
	doc := excelDoc(sh)
	b := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{})
	g := newGrid(t.Context(), doc, sh)
	b.heightsOf(t, g)
	if h := g.rowHeight(0); !near(h, 14.52, 1e-9) {
		t.Errorf("row of 30 point text %v, want the default 14.52", h)
	}
	if h := g.rowHeight(1); !near(h, 5.76, 1e-9) {
		t.Errorf("row of 5.76 points %v, want it kept", h)
	}
	if h := g.rowHeight(2); h < 2*14.52-1e-9 || !near(math.Mod(h+1e-9, 14.52), 0, 1e-6) {
		t.Errorf("row of wrapped text %v, want whole default rows of 14.52", h)
	}
	if h := g.rowHeight(3); !near(h, 14.52, 1e-9) {
		t.Errorf("row of wrapped top-aligned text %v, want the default 14.52", h)
	}
	doc.ExcelRules = false
	b = newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{})
	g = newGrid(t.Context(), doc, sh)
	b.heightsOf(t, g)
	if h := g.rowHeight(0); h <= 30 {
		t.Errorf("row of 30 point text %v by Calc's rules, want it grown", h)
	}
}

// TestFont_Substitute locks the family list a cell font draws with: its
// families, fontconfig's generic aliases resolved, then Noto Sans, the
// face LibreOffice substitutes for a family nothing serves, or Arial,
// Excel's, but for an East Asian face, named in its script or a Korean
// face of Windows in English; such a family is not served under either
// rule.
func TestFont_Substitute(t *testing.T) {
	tests := []struct {
		families []string
		excel    bool
		want     []string
	}{
		{[]string{"Aptos Narrow"}, false, []string{"Aptos Narrow", "Noto Sans"}},
		{[]string{"Calibri", "sans"}, false, []string{"Calibri", "sans-serif", "Noto Sans"}},
		{[]string{"FreeSans"}, true, []string{"FreeSans", "Arial", "MS Gothic"}},
		{[]string{"돋움"}, true, []string{"돋움", "Noto Sans"}},
		{[]string{"Dotum"}, true, []string{"Dotum", "Noto Sans"}},
		{[]string{"Malgun Gothic"}, true, []string{"Malgun Gothic", "Noto Sans"}},
	}
	for _, tc := range tests {
		got := font{families: tc.families}.cssFamilies(tc.excel)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%v: %v, want %v", tc.families, got, tc.want)
		}
	}
	// Under Excel's rules a font sets its East Asian characters in MS
	// Gothic after the Latin faces, one of a serif or monospaced face
	// measured in MS Mincho, in the theme's scheme or not; Calc's rules
	// keep the fonts' own.
	themed := []struct {
		f     font
		excel bool
		want  []string
	}{
		{font{families: []string{"Calibri"}, theme: true}, true, []string{"Calibri", "Arial", "MS Gothic"}},
		{font{families: []string{"Calibri"}}, true, []string{"Calibri", "Arial", "MS Gothic"}},
		{font{families: []string{"Times New Roman"}}, true, []string{"Times New Roman", "Arial", "MS Mincho"}},
		{font{families: []string{"Times New Roman"}, theme: true}, true, []string{"Times New Roman", "Arial", "MS Mincho"}},
		{font{families: []string{"Consolas"}}, true, []string{"Consolas", "Arial", "MS Mincho"}},
		{font{families: []string{"Tahoma"}}, true, []string{"Tahoma", "Arial", "MS Gothic"}},
		{font{families: []string{"Calibri"}, theme: true}, false, []string{"Calibri", "Noto Sans"}},
	}
	for _, tc := range themed {
		got := tc.f.cssFamilies(tc.excel)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("theme %v, excel %v: %v, want %v", tc.f.theme, tc.excel, got, tc.want)
		}
	}
	m := newMeasurer(context.Background(), pinnedFonts(t), "")
	m.fallback = text.FallbackLibreOffice
	unknown := font{families: []string{"Aptos Narrow"}, size: 11}
	noto := m.width(font{families: []string{"Noto Sans"}, size: 11}, "Monday")
	if w := m.width(unknown, "Monday"); !near(w, noto, 1e-9) {
		t.Errorf("an unknown family measures %v, Noto Sans %v", w, noto)
	}
	if m.served(unknown) {
		t.Errorf("an unknown family is served")
	}
	xm := newMeasurer(context.Background(), pinnedFonts(t), "")
	xm.fallback = text.FallbackExcel
	arial := xm.width(font{families: []string{"Arial"}, size: 11}, "Monday")
	if w := xm.width(unknown, "Monday"); !near(w, arial, 1e-9) || near(w, noto, 1e-6) {
		t.Errorf("an unknown family measures %v under Excel's rules, Arial %v", w, arial)
	}
	if xm.served(unknown) {
		t.Errorf("an unknown family is served under Excel's rules")
	}
}

// TestOptimalHeights_ExcelFitRows locks the rows of a book Excel measures
// as it opens it (FitRows): a row without a custom height fits the tallest
// font of its cells on the screen, at 121 printer pixels a 20-pixel
// standard row, an empty styled cell's font included, Calibri 14 at 25
// pixels, 151; a row stored shorter than its text, 14.45 points, prints
// at its fit; a row of smaller text keeps the default; a custom row keeps
// its height. A row stored shorter than its wrapped lines, bottom-aligned or
// top-aligned, grows to them, a standard row each in the Normal font; one
// stored taller keeps its height, and so does one whose wrapped lines stand
// in a merge.
func TestOptimalHeights_ExcelFitRows(t *testing.T) {
	c14 := &Style{Font: Font{Families: []string{"Carlito"}, Size: 14}}
	bottom := &Style{Align: Alignment{Wrap: true, Vertical: VBottom}}
	top := &Style{Align: Alignment{Wrap: true, Vertical: VTop}}
	sh := &Sheet{Name: "S", Merges: []Range{{FirstRow: 11, LastRow: 11, FirstColumn: 0, LastColumn: 1}}, Rows: []Row{
		{Index: 0, Cells: []Cell{textCell(0, "label", nil), textCell(1, "fourteen", c14)}},
		{Index: 1, Height: 116 * excelPixel, Cells: []Cell{textCell(0, "stored", nil)}},
		{Index: 2, Cells: []Cell{textCell(0, "label", nil), {Column: 1, Style: c14}}},
		{Index: 3, Height: 116 * excelPixel, CustomHeight: true, Cells: []Cell{textCell(0, "custom", c14)}},
		// Text smaller than the Normal font keeps the default row.
		{Index: 4, Cells: []Cell{textCell(0, "small", &Style{Font: Font{Families: []string{"Carlito"}, Size: 8}})}},
		// A cell without a format is measured in the Normal font, whatever
		// its column's.
		{Index: 5, Cells: []Cell{textCell(2, "unformatted", nil)}},
		{Index: 6, Height: 116 * excelPixel, Cells: []Cell{textCell(0, "small", &Style{Font: Font{Families: []string{"Carlito"}, Size: 8}, Align: Alignment{Wrap: true}})}},
		// A face no font serves is measured as the Default font.
		{Index: 7, Cells: []Cell{textCell(0, "unserved", &Style{Font: Font{Families: []string{"No Such Face"}, Size: 14}})}},
		{Index: 8, Height: 242 * excelPixel, Cells: []Cell{textCell(0, "one\ntwo\nthree", bottom)}},
		{Index: 9, Height: 242 * excelPixel, Cells: []Cell{textCell(0, "one\ntwo\nthree", top)}},
		{Index: 10, Height: 400 * excelPixel, Cells: []Cell{textCell(0, "one\ntwo\nthree", top)}},
		{Index: 11, Height: 242 * excelPixel, Cells: []Cell{textCell(0, "one\ntwo\nthree", bottom)}},
	}, Columns: []Column{{First: 2, Last: 2, Style: c14}}}
	for _, fit := range []bool{false, true} {
		doc := excelDoc(sh)
		doc.StandardScreenRow, doc.FitRows = 20, fit
		b := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{})
		g := newGrid(t.Context(), doc, sh)
		b.heightsOf(t, g)
		want := []float64{121, 116, 121, 116, 121, 121, 116, 121, 242, 242, 400, 242}
		if fit {
			want = []float64{151, 121, 151, 116, 121, 121, 116, 121, 363, 363, 400, 242}
		}
		for r, w := range want {
			if got := math.Round(g.rowHeight(r) / excelPixel); got != w {
				t.Errorf("FitRows %v: row %d %v printer pixels, want %v", fit, r, got, w)
			}
		}
	}
}

// TestOptimalHeights_ExcelRefitStored locks the rows of a book whose fonts
// Excel knows (RefitStored) that store a height without customHeight:
// each takes the fit of its cells' fonts, lower or higher than the
// stored height, an empty styled cell's font included, and sets its
// bottom-aligned text above the deepest font, a wrapped cell beside a plain
// one included; a row of wrapped text alone, a custom row, a row without a stored height, a row of a thick border
// stored taller than its fit and a row holding a font of the theme's
// scheme keep theirs.
func TestOptimalHeights_ExcelRefitStored(t *testing.T) {
	c20 := &Style{Font: Font{Families: []string{"Carlito"}, Size: 20}}
	wrap := &Style{Align: Alignment{Wrap: true}}
	theme := &Style{Font: Font{Families: []string{"Carlito"}, Size: 20, Theme: true}}
	stored := 250 * excelPixel
	sh := &Sheet{Name: "S", Rows: []Row{
		{Index: 0, Height: stored, Cells: []Cell{textCell(0, "label", nil)}},
		{Index: 1, Height: 10, Cells: []Cell{textCell(0, "label", nil)}},
		{Index: 2, Height: stored, Cells: []Cell{textCell(0, "label", nil), textCell(1, "twenty", c20)}},
		{Index: 3, Height: stored, Cells: []Cell{textCell(0, "label", nil), {Column: 1, Style: c20}}},
		{Index: 4, Height: stored, Cells: []Cell{textCell(0, "label", wrap)}},
		{Index: 5, Height: stored, CustomHeight: true, Cells: []Cell{textCell(0, "custom", nil)}},
		{Index: 6, Cells: []Cell{textCell(0, "label", nil), textCell(1, "twenty", c20)}},
		{Index: 7, Height: stored, ThickBottom: true, Cells: []Cell{textCell(0, "label", nil)}},
		{Index: 8, Height: stored, Cells: []Cell{textCell(0, "label", nil), textCell(1, "theme", theme)}},
		{Index: 9, Height: stored, Cells: []Cell{textCell(0, "label", nil), textCell(1, "wraps", wrap)}},
	}}
	for _, refit := range []bool{false, true} {
		doc := excelDoc(sh)
		doc.StandardScreenRow, doc.RefitStored = 20, refit
		b := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{})
		g := newGrid(t.Context(), doc, sh)
		b.heightsOf(t, g)
		want := []float64{250, math.Round(10 / excelPixel), 250, 250, 250, 250, 121, 250, 250, 250}
		if refit {
			want = []float64{121, 121, 211, 211, 250, 250, 121, 250, 250, 121}
		}
		for r, w := range want {
			if got := math.Round(g.rowHeight(r) / excelPixel); got != w {
				t.Errorf("RefitStored %v: row %d %v printer pixels, want %v", refit, r, got, w)
			}
		}
		if d := g.drops[2]; refit != (d > 0) || g.drops[0] != 0 || g.drops[6] != 0 {
			t.Errorf("RefitStored %v: drops %v, want one under the Calibri 20 rows alone", refit, g.drops)
		}
	}
}

// TestOptimalHeights_ExcelThickRows locks the rows Excel grows for a
// thick border in a book it fits: a row marked thickTop or thickBot is the
// standard row's 20 screen pixels plus one for each mark, 127 or 133
// printer pixels, or the taller height it stores, a row of a smaller font
// its font's pixels and the mark; a custom row keeps its height, a
// row of wrapped text what the other rules give it, and a book Excel does
// not fit (neither FitRows nor RefitStored) the stored height.
func TestOptimalHeights_ExcelThickRows(t *testing.T) {
	wrap := &Style{Align: Alignment{Wrap: true}}
	stored := 121 * excelPixel
	sh := &Sheet{Name: "S", Rows: []Row{
		{Index: 0, ThickTop: true, Cells: []Cell{textCell(0, "top", nil)}},
		{Index: 1, Height: stored, ThickBottom: true, Cells: []Cell{textCell(0, "bottom", nil)}},
		{Index: 2, Height: stored, ThickTop: true, ThickBottom: true, Cells: []Cell{textCell(0, "both", nil)}},
		{Index: 3, Height: stored, CustomHeight: true, ThickBottom: true, Cells: []Cell{textCell(0, "custom", nil)}},
		{Index: 4, Height: stored, ThickBottom: true, Cells: []Cell{textCell(0, "wrapped words", wrap)}},
		{Index: 5, Height: 200 * excelPixel, ThickTop: true, Cells: []Cell{{Column: 0, Style: &Style{}}}},
		{Index: 6, Height: 100 * excelPixel, ThickTop: true, Cells: []Cell{textCell(0, "small", &Style{Font: Font{Families: []string{"Carlito"}, Size: 8}})}},
	}}
	for _, mode := range []string{"fit", "refit", "neither"} {
		doc := excelDoc(sh)
		doc.StandardScreenRow = 20
		doc.FitRows, doc.RefitStored = mode == "fit", mode == "refit"
		b := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{})
		g := newGrid(t.Context(), doc, sh)
		b.heightsOf(t, g)
		want := []float64{127, 127, 133, 121, 121, 200, 100}
		switch mode {
		case "fit":
			// The wrapped row grows to its two lines.
			want[4] = 242
		case "neither":
			want = []float64{121, 121, 121, 121, 121, 200, 100}
		}
		for r, w := range want {
			if got := math.Round(g.rowHeight(r) / excelPixel); got != w {
				t.Errorf("%s: row %d %v printer pixels, want %v", mode, r, got, w)
			}
		}
	}
}

// TestCalcStandardHeight locks Calc's optimal height of a row of one
// plain line: the size in twips times 1.18, truncated, plus the top and
// bottom margins, less 23 twips, the face playing no part.
func TestCalcStandardHeight(t *testing.T) {
	one := [4]float64{1, 1, 1, 1}
	tests := []struct {
		size float64
		pad  [4]float64
		want float64
	}{
		{11, one, 13.8},
		{12, one, 15},
		{24, one, 29.15},
		{40, one, 48.05},
		{10.5, one, 13.2},
		{10, [4]float64{1.3896, 1, 1.3896, 1}, 13.45},
	}
	for _, tc := range tests {
		if got := calcStandardHeight(tc.size, tc.pad); !near(got, tc.want, 1e-9) {
			t.Errorf("size %v padding %v: %v, want %v", tc.size, tc.pad, got, tc.want)
		}
	}
}

// TestOptimalHeights_CalcStandard locks the rows Calc measures by their
// cells' font sizes: a stored height Calc's measure lowers, an empty
// styled cell, the document default's floor, and the rows it leaves alone,
// a custom one and one of wrapped text taller than its stored height.
func TestOptimalHeights_CalcStandard(t *testing.T) {
	carlito := &Style{Font: Font{Families: []string{"Carlito"}, Size: 11}}
	big := &Style{Font: Font{Size: 18}}
	sh := &Sheet{Name: "S", Rows: []Row{
		{Index: 0, Height: 14.5, Cells: []Cell{textCell(0, "Carlito", carlito)}},
		{Index: 1, Height: 12.8, Cells: []Cell{textCell(0, "a", nil), {Column: 1, Style: big}}},
		{Index: 2, Height: 30, Cells: []Cell{textCell(0, "small", nil)}},
		{Index: 3, Height: 30, CustomHeight: true, Cells: []Cell{textCell(0, "small", nil)}},
		{Index: 4, Height: 12.8, Cells: []Cell{textCell(0, "Liberation Sans", &Style{Font: Font{Size: 24}})}},
	}}
	doc := newDoc(sh)
	b := newBuilder(context.Background(), doc, pinnedFonts(t), office.Options{})
	g := newGrid(t.Context(), doc, sh)
	b.heightsOf(t, g)
	// The grid prints a row in whole hundredths of a millimetre, as Calc:
	// 276 twips print 13.78 points.
	for ri, want := range []float64{13.78, 22.03, 12.78, 29.99, 29.14} {
		if h := g.rowHeight(ri); !near(h, want, 0.01) {
			t.Errorf("row %d: %v, want %v", ri, h, want)
		}
	}
}

// TestFittedRow locks that Excel's fitted rows of a Microsoft family come from
// the table at the sizes it lists, for a family another face draws, its own
// does or none does, and nowhere else.
func TestFittedRow(t *testing.T) {
	t.Parallel()
	m := newMeasurer(t.Context(), pinnedFonts(t), "")
	tests := []struct {
		name   string
		f      font
		want   float64
		wantOK bool
	}{
		{"comic sans ms by comic relief", font{families: []string{"Comic Sans MS"}, size: 20}, 42, true},
		{"case and spaces", font{families: []string{" comic SANS ms "}, size: 10}, 21, true},
		{"yu gothic served by none", font{families: []string{"Yu Gothic"}, size: 20}, 44, true},
		{"verdana by itself", font{families: []string{"Verdana"}, size: 10}, 17, true},
		{"italic", font{families: []string{"Verdana"}, size: 10, italic: true}, 17, true},
		{"measured as a Normal font", font{families: []string{"Georgia"}, size: 14}, 24, true},
		{"italic outside", font{families: []string{"Georgia"}, size: 10, italic: true}, 0, false},
		{"size outside", font{families: []string{"Comic Sans MS"}, size: 16}, 0, false},
		{"bold", font{families: []string{"Comic Sans MS"}, size: 20, bold: true}, 0, false},
		{"family outside", font{families: []string{"Calibri"}, size: 20}, 0, false},
	}
	for _, tt := range tests {
		got, ok := m.fittedRow(tt.f)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("%s: %v, %v, want %v, %v", tt.name, got, ok, tt.want, tt.wantOK)
		}
	}
}

// TestMeasurer_RecordsNoSymbolFont measures a cell of a symbol font without
// recording the text face its letters are measured in: the layout sets the
// cell, in the face that draws the symbols. A cell of a text font is set as it
// was measured, and is recorded.
func TestMeasurer_RecordsNoSymbolFont(t *testing.T) {
	t.Parallel()
	for family, want := range map[string]int{"Wingdings": 0, "Gill Sans MT": 1} {
		var missing text.Substitutions
		m := newMeasurer(t.Context(), pinnedFonts(t).Recording(&missing), "")
		if w := m.width(font{families: []string{family}, size: 20}, "n"); w <= 0 {
			t.Errorf("%s: width %v", family, w)
		}
		if got := missing.List(); len(got) != want {
			t.Errorf("%s: %+v recorded, want %d", family, got, want)
		}
	}
}

// TestMeasurer_StandInLine locks that text of a family of Office's another
// stands in for takes the line of Office's face, 2306 units of 2048 for Eras
// Light ITC, letters outside ASCII included, a character that falls back to
// another face still growing it, and that only Office's names do so.
//
// # Corpus evidence
//
//   - govdocs/xlsx 214/214553.xlsx: Excel prints its rows of Eras Light ITC,
//     without heights of their own, on six pages; on Carlito's line, 2500
//     units, they take seven.
func TestMeasurer_StandInLine(t *testing.T) {
	t.Parallel()
	f := font{families: []string{"Eras Light ITC"}, size: 20}
	office := newMeasurer(t.Context(), pinnedFonts(t).WithOfficeFamilies(), "")
	plain := newMeasurer(t.Context(), pinnedFonts(t), "")
	const want = 2306.0 * 20 / 2048
	for _, s := range []string{"rows", "élevé"} {
		if h := office.textLineHeight(f, s); !near(h, want, 1e-6) {
			t.Errorf("%q: line %v, want %v", s, h, want)
		}
	}
	if h := office.textLineHeight(f, "行"); h <= want {
		t.Errorf("a line of a Chinese character is %v high, want more than %v", h, want)
	}
	if a, d := office.ascent(f), office.descent(f); !near(a, 1810.0*20/2048, 1e-6) || !near(d, 496.0*20/2048, 1e-6) {
		t.Errorf("ascent %v and descent %v", a, d)
	}
	if w := office.digit(f); w != 1098.0/2048 {
		t.Errorf("the widest digit is %v em, want Eras Light's 1098 / 2048", w)
	}
	if w := plain.digit(f); w == 1098.0/2048 {
		t.Error("without Office's names the widest digit is Eras Light's")
	}
	if h := plain.lineHeight(f); near(h, want, 0.1) {
		t.Errorf("without Office's names the line is %v, Eras Light's", h)
	}
}

// TestOptimalHeights_ValuesThatDoNotFit locks that a row takes the height of
// its font whatever its cell shows: a value, one too wide for its column, or
// a format's fill alone.
func TestOptimalHeights_ValuesThatDoNotFit(t *testing.T) {
	font := Font{Families: []string{"Liberation Sans"}, Size: 20}
	doc := newDoc(&Sheet{Name: "S", DefaultColumnWidth: 30, Rows: []Row{
		{Index: 0, Cells: []Cell{numCell(0, 1, &Style{Font: font})}},
		{Index: 1, Cells: []Cell{numCell(0, 123456789, &Style{Font: font, Format: "0.00"})}},
		{Index: 2, Cells: []Cell{numCell(0, 1, &Style{Font: font, Format: "*-"})}},
	}})
	var ys []float64
	for _, r := range runs(convert(t, doc, office.Options{}).Pages[0]) {
		ys = append(ys, r.y)
	}
	if len(ys) != 3 || ys[0]-ys[1] < 20 || !near(ys[0]-ys[1], ys[1]-ys[2], 1e-6) {
		t.Errorf("baselines %v, want three as far apart as a line of 20 points", ys)
	}
}
