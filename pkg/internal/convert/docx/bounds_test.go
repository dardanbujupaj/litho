package docx

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/models"
)

// openLinks returns a paragraph of n HYPERLINK fields that never end.
func openLinks(n int) string {
	field := `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>HYPERLINK "https://example.com/"</w:instrText></w:r>` +
		`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>x</w:t></w:r>`
	return `<w:p>` + strings.Repeat(field, n) + `</w:p>`
}

// TestFields_OpenLinks counts the hyperlinks fields leave open as nested
// elements: they fail past the depth the caller sets, naming it.
func TestFields_OpenLinks(t *testing.T) {
	t.Parallel()
	const depth = 32
	for n, want := range map[int]string{depth: "", depth + 1: "MaxConvertDepth"} {
		ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertDepth: depth})
		_, err := Convert(ctx, bytes.NewReader(docx(t, openLinks(n), nil)), testFonts(t), office.Options{})
		done()
		if got := limits.Field(err); got != want || (err == nil) != (want == "") {
			t.Errorf("%d open links under a depth of %d: %v, want the field %q", n, depth, err, want)
		}
	}
}

// TestFields_HidingNested hides a field's content by the fields around it,
// and shows it again once they end.
func TestFields_HidingNested(t *testing.T) {
	t.Parallel()
	char := func(kind string) string { return `<w:r><w:fldChar w:fldCharType="` + kind + `"/></w:r>` }
	text := func(s string) string { return `<w:r><w:t>` + s + `</w:t></w:r>` }
	instr := func(s string) string { return `<w:r><w:instrText xml:space="preserve">` + s + `</w:instrText></w:r>` }
	body := `<w:p>` + text("a") +
		char("begin") + instr("SET b ") + char("begin") + instr("QUOTE") + char("separate") + text("in the instruction") + char("end") +
		char("separate") + text("hidden") + char("begin") + instr("QUOTE") + char("separate") + text("in the result") + char("end") + char("end") +
		text("b") + char("begin") + instr("QUOTE") + char("separate") + text("c") + char("end") + `</w:p>`
	if got := textOf(build(t, body, nil).root); got != "abc" {
		t.Errorf("text %q, want abc", got)
	}
}

// TestFieldCase_Empty leaves the empty result of a field empty whatever its
// case switch.
func TestFieldCase_Empty(t *testing.T) {
	t.Parallel()
	for _, sw := range []string{"FirstCap", "Caps", "Upper", "Lower"} {
		if got := fieldCase("", []string{"STYLEREF", `\*`, sw}); got != "" {
			t.Errorf("%s of an empty result: %q", sw, got)
		}
	}
}

// TestParaStyle_LineMultiple keeps a proportional line spacing up to the most
// lines Word sets.
func TestParaStyle_LineMultiple(t *testing.T) {
	t.Parallel()
	for line, want := range map[int]float64{2 * 240: 2, 12 * 240: 12, maxLineMultiple * 240: maxLineMultiple, 1 << 20: maxLineMultiple} {
		b := build(t, `<w:p><w:pPr><w:spacing w:line="`+strconv.Itoa(line)+`" w:lineRule="auto"/></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`, nil)
		if got := role(b.root, "P")[0].Style.LineHeight; got != (css.Dimension{Kind: css.Number, Value: want}) {
			t.Errorf("line %d: line height %+v, want %v lines", line, got, want)
		}
	}
}

// TestCountStart bounds the first number of a list and the one its override
// restarts it at alike.
func TestCountStart(t *testing.T) {
	t.Parallel()
	numbering := `<w:numbering ` + nsDecl + `><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="2147483647"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1"/></w:lvl></w:abstractNum>` +
		`<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num>` +
		`<w:num w:numId="2"><w:abstractNumId w:val="0"/><w:lvlOverride w:ilvl="0"><w:startOverride w:val="2147483647"/></w:lvlOverride></w:num></w:numbering>`
	d := build(t, `<w:p/>`, map[string]string{"word/numbering.xml": numbering}).d
	first, _ := d.numbering.nums[1].next(0)
	if over, _ := d.numbering.nums[2].next(0); over != first {
		t.Errorf("a list starts at %s, its override at %s", first, over)
	}
}

// TestParseWidth_NotANumber reads no width from a percentage that is no
// number.
func TestParseWidth_NotANumber(t *testing.T) {
	t.Parallel()
	for val, want := range map[string]*widthSpec{"NaN%": nil, "x%": nil, "50%": {kind: "pct", v: 0.5}, "Inf%": {kind: "pct", v: maxWidthShare}} {
		got := parseWidth(&ooxml.Element{Space: w, Local: "tcW", Attrs: []xml.Attr{wAttr("type", "pct"), wAttr("w", val)}})
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%s: %+v, want %+v", val, got, want)
		}
	}
}

// TestDataBinding_CheckBox keeps the glyph of a bound check box, not the
// value its store holds.
func TestDataBinding_CheckBox(t *testing.T) {
	t.Parallel()
	const box = `<w14:checkbox xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w14:checked w14:val="1"/></w14:checkbox>`
	body := boundControl(box, "", "/on[1]", "{11111111-2222-3333-4444-555555555555}", "x")
	doc := convertBytes(t, boundPackage(t, body, `<on>true</on>`), office.Options{})
	if got := docText(doc); got != "x" {
		t.Errorf("text %q, want the check box's x", got)
	}
}

// TestComments_PastTheDepth fails when the comments part passes a limit,
// naming it, rather than leaving the comments out.
func TestComments_PastTheDepth(t *testing.T) {
	t.Parallel()
	const depth = 32
	comments := `<w:comments ` + nsDecl + `>` + strings.Repeat(`<w:sdt>`, depth) + strings.Repeat(`</w:sdt>`, depth) + `</w:comments>`
	ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertDepth: depth})
	defer done()
	_, err := Convert(ctx, bytes.NewReader(docx(t, `<w:p/>`, map[string]string{"word/comments.xml": comments})), testFonts(t), office.Options{Comments: models.CommentsAnnotations})
	if limits.Field(err) != "MaxConvertDepth" {
		t.Errorf("comments nested past the depth: %v, want an error naming MaxConvertDepth", err)
	}
}

// TestNumber_LabelCharged refuses the text a list level repeats in each of
// its labels past the memory budget.
func TestNumber_LabelCharged(t *testing.T) {
	const items, text, budget = 400, 1 << 18, 64 << 20
	numbering := `<w:numbering ` + nsDecl + `><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:suff w:val="nothing"/><w:lvlText w:val="` +
		strings.Repeat("a", text) + `%1"/></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`
	body := strings.Repeat(`<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`, items)
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: budget})
	defer done()
	pkg, err := ooxml.Open(ctx, docx(t, body, map[string]string{"word/numbering.xml": numbering}))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(ctx, pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range d.body(d.root) {
		d.sectionNode(s, nil)
	}
	if limits.Field(d.err) != "MaxConvertMemoryBytes" {
		t.Errorf("%d labels of %d KiB under a budget of %d MiB: %v", items, text>>10, budget>>20, d.err)
	}
}

// TestCombineGroup reads the same runs as two lines in one as reading the
// runs from each on does.
func TestCombineGroup(t *testing.T) {
	t.Parallel()
	run := func(text string) *ooxml.Element {
		r := &ooxml.Element{Space: w, Local: "r", Children: []*ooxml.Element{
			{Space: w, Local: "rPr", Children: []*ooxml.Element{{Space: w, Local: "eastAsianLayout", Attrs: []xml.Attr{wAttr("combine", "1"), wAttr("id", "7")}}}},
		}}
		if text == "/" {
			r.Children = append(r.Children, &ooxml.Element{Space: w, Local: "br"})
		} else {
			r.Children = append(r.Children, &ooxml.Element{Space: w, Local: "t", Text: text})
		}
		return r
	}
	for _, runs := range [][]string{
		{"ab", "c"}, {"a", "b"}, {"a", ""}, {"", "", "ab"}, {"a", "/", "b", "c"}, {"/", "/"}, {"ab", "/", "a"}, {"a", "b", "c", "", ""},
	} {
		var kids []*ooxml.Element
		for _, s := range runs {
			kids = append(kids, run(s))
		}
		if n := combinedRuns(kids); n != len(kids) {
			t.Fatalf("%q: %d runs combined, want all", runs, n)
		}
		g := combineGroupOf(kids, 0)
		for i := range runs {
			rest := strings.Join(runs[i:], "")
			want := !strings.Contains(rest, "/") && len(rest) >= 2
			if got := g.combines(i); got != want {
				t.Errorf("%q from run %d: combined %v, want %v", runs, i, got, want)
			}
		}
	}
}

// TestPageOf_Gutter gives the drawings of a section the page its text has:
// a gutter above the text or on its right leaves its left edge alone.
func TestPageOf_Gutter(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ settings, sect string }{
		"top":  {`<w:gutterAtTop/>`, ``},
		"rtl":  {``, `<w:rtlGutter/>`},
		"left": {``, ``},
	} {
		b := build(t, `<w:p/><w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:gutter="720"/>`+tc.sect+`</w:sectPr>`,
			map[string]string{"word/settings.xml": `<w:settings ` + nsDecl + `>` + tc.settings + `</w:settings>`})
		page, sec := b.d.pageOf(b.d.root.Child(w, "body").Child(w, "sectPr")), b.secs[0]
		if page.margin != sec.margin || page.gutter != sec.gutter || page.contentWidth() != sec.contentWidth() {
			t.Errorf("%s: margins %v, gutter %v and width %v, want %v, %v and %v", name,
				page.margin, page.gutter, page.contentWidth(), sec.margin, sec.gutter, sec.contentWidth())
		}
	}
}

// TestTable_Canceled stops at a table's rows once the conversion is canceled.
func TestTable_Canceled(t *testing.T) {
	t.Parallel()
	b := build(t, `<w:p/>`, nil)
	rows := make([]*ooxml.Element, 1000)
	for i := range rows {
		rows[i] = &ooxml.Element{Space: w, Local: "tr", Children: []*ooxml.Element{{Space: w, Local: "tc"}}}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b.d.ctx = ctx
	n := b.d.table(&story{part: b.d.main}, &ooxml.Element{Space: w, Local: "tbl", Children: rows}, 0)
	if n != nil || !errors.Is(b.d.err, context.Canceled) {
		t.Errorf("a canceled table: node %v, error %v", n, b.d.err)
	}
}
