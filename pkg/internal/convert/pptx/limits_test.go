package pptx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRead_IsWhole reads slides that hold more than any slide shows: nothing
// of them is left out, and nothing is warned of.
func TestRead_IsWhole(t *testing.T) {
	t.Parallel()
	box := func(body string) string { return textBox("TB", 0, 0, 914400, 914400, `<a:bodyPr/>`+body) }
	run := `<a:r><a:rPr lang="en-US"/><a:t>x</a:t></a:r>`
	first := func(s *slides.Slide) *slides.Shape { return s.Shapes[0] }
	col := `<a:gridCol w="12700"/>`
	cell := `<a:tc><a:txBody><a:bodyPr/><a:p/></a:txBody><a:tcPr/></a:tc>`
	table := func(cols, rows int) string {
		return `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="6" name="T"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></p:xfrm>` +
			`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl><a:tblGrid>` + strings.Repeat(col, cols) + `</a:tblGrid>` +
			strings.Repeat(`<a:tr h="12700">`+cell+`</a:tr>`, rows) + `</a:tbl></a:graphicData></a:graphic></p:graphicFrame>`
	}
	styled := func(props string) string {
		return `<p:sp><p:nvSpPr><p:cNvPr id="5" name="S"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="12700" cy="12700"/></a:xfrm>` + props + `</p:spPr></p:sp>`
	}
	gs := `<a:gs pos="50000"><a:srgbClr val="FF0000"/></a:gs><a:gs pos="60000"><a:srgbClr val="00FF00"/></a:gs>`
	for _, tc := range []struct {
		name, tree string
		count      func(s *slides.Slide) int
		want       int
	}{
		{"groups", strings.Repeat(`<p:grpSp><p:nvGrpSpPr><p:cNvPr id="4" name="G"/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>`, 100) + box(`<a:p>`+run+`</a:p>`) + strings.Repeat(`</p:grpSp>`, 100), func(s *slides.Slide) int {
			n := 0
			for sh := first(s); len(sh.Kids) > 0; sh = sh.Kids[0] {
				n++
			}
			return n
		}, 100},
		{"paragraphs", box(strings.Repeat(`<a:p/>`, 10_001)), func(s *slides.Slide) int { return len(first(s).Text.Paragraphs) }, 10_001},
		{"runs", box(`<a:p>` + strings.Repeat(run, 10_001) + `</a:p>`), func(s *slides.Slide) int { return len(first(s).Text.Paragraphs[0].Runs) }, 10_001},
		{"pieces of a run", box(`<a:p><a:r><a:rPr lang="en-US"/><a:t>` + strings.Repeat("a \u05e9 ", 200) + `</a:t></a:r></a:p>`), func(s *slides.Slide) int { return len(first(s).Text.Paragraphs[0].Runs) }, 400},
		{"tab stops", box(`<a:p><a:pPr marL="457200" indent="-457200"><a:tabLst>` + strings.Repeat(`<a:tab pos="12700"/>`, 100) + `</a:tabLst></a:pPr>` + run + `</a:p>`), func(s *slides.Slide) int { return len(first(s).Text.Paragraphs[0].TabStops) }, 101},
		{"table columns", table(1001, 1), func(s *slides.Slide) int { return len(first(s).Table.ColumnWidths) }, 1001},
		{"table rows", table(1, 1001), func(s *slides.Slide) int { return len(first(s).Table.Rows) }, 1001},
		{"gradient stops", styled(`<a:gradFill><a:gsLst>` + strings.Repeat(gs, 1) + strings.Repeat(`<a:gs pos="70000"><a:srgbClr val="0000FF"/></a:gs>`, 70) + `<a:gs pos="80000"><a:srgbClr val="FFFFFF"/></a:gs></a:gsLst></a:gradFill>`), func(s *slides.Slide) int {
			st := first(s).Fill.Gradient.Stops
			if st[len(st)-1].Color.R != 1 {
				return 0
			}
			return 1
		}, 1},
		{"dashes", styled(`<a:ln w="12700"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill><a:custDash>` + strings.Repeat(`<a:ds d="100000" sp="100000"/>`, 40) + `</a:custDash></a:ln>`), func(s *slides.Slide) int { return len(first(s).Line.Dash) }, 80},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: tc.tree}}})
			if got := tc.count(doc.Slides[0]); got != tc.want {
				t.Errorf("%d, want %d", got, tc.want)
			}
			if len(warnings) != 0 {
				t.Errorf("warnings %v, want none", warnings)
			}
		})
	}
}

// TestRead_CommentsAreWhole keeps every reply of a thread and the whole text
// of a comment.
func TestRead_CommentsAreWhole(t *testing.T) {
	t.Parallel()
	body := func(s string) string {
		return `<p188:txBody><a:bodyPr/><a:p><a:r><a:t>` + s + `</a:t></a:r></a:p></p188:txBody>`
	}
	long := strings.Repeat("x", 100_000)
	d := testDeck{slides: []testSlide{{
		tree: title("T"),
		rels: `<Relationship Id="rIdM" Type="` + relModernComments + `" Target="../comments/modernComment1.xml"/>`,
	}}, parts: map[string]string{
		"ppt/comments/modernComment1.xml": `<p188:cmLst xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:p188="` + nsP188 + `"><p188:cm id="{C}" authorId="{A}"><p188:replyLst>` +
			strings.Repeat(`<p188:reply id="{R}" authorId="{A}">`+body("r")+`</p188:reply>`, 2000) + `</p188:replyLst>` + body(long) + `</p188:cm></p188:cmLst>`,
	}}
	doc, _, warnings, err := load(context.Background(), bytes.NewReader(zipFiles(t, deckFiles(d))), testFonts(t), office.Options{Comments: models.CommentsAnnotations})
	if err != nil {
		t.Fatal(err)
	}
	c := doc.Slides[0].Comments[0].Comment
	if len(c.Replies) != 2000 || c.Text != long {
		t.Errorf("%d replies and %d bytes of text", len(c.Replies), len(c.Text))
	}
	if len(warnings) != 0 {
		t.Errorf("warnings %v", warnings)
	}
}

// TestChartShapes_DrawItself reads a chart whose drawing part holds the same
// chart: it is drawn once inside itself, not again and again.
func TestChartShapes_DrawItself(t *testing.T) {
	t.Parallel()
	frame := func(p string) string {
		return `<` + p + `:graphicFrame><` + p + `:nvGraphicFramePr><` + p + `:cNvPr id="6" name="Chart 1"/><` + p + `:cNvGraphicFramePr/></` + p + `:nvGraphicFramePr><` + p + `:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></` + p + `:xfrm>` +
			`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" r:id="rIdC"/></a:graphicData></a:graphic></` + p + `:graphicFrame>`
	}
	chart := `<Relationship Id="rIdC" Type="` + tRelChart + `" Target="../charts/chart1.xml"/>`
	anchor := `<cdr:relSizeAnchor><cdr:from><cdr:x>0</cdr:x><cdr:y>0</cdr:y></cdr:from><cdr:to><cdr:x>1</cdr:x><cdr:y>1</cdr:y></cdr:to>` + frame("cdr") + `</cdr:relSizeAnchor>`
	doc, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: frame("p"), rels: chart}}, parts: map[string]string{
		"ppt/charts/chart1.xml":                `<c:chartSpace xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart"/>`,
		"ppt/charts/_rels/chart1.xml.rels":     `<Relationships ` + relsNS + `><Relationship Id="rIdU" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chartUserShapes" Target="../drawings/drawing1.xml"/></Relationships>`,
		"ppt/drawings/drawing1.xml":            `<c:userShapes xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:cdr="http://schemas.openxmlformats.org/drawingml/2006/chartDrawing" ` + nsDecl + `>` + anchor + anchor + `</c:userShapes>`,
		"ppt/drawings/_rels/drawing1.xml.rels": `<Relationships ` + relsNS + `>` + chart + `</Relationships>`,
	}})
	g := doc.Slides[0].Shapes[0]
	if len(g.Kids) != 3 || g.Kids[1].Kind != slides.KindChart || g.Kids[2].Kind != slides.KindChart {
		t.Errorf("shapes %q, want the chart and its two charts", shapeNames(g.Kids))
	}
	if !slices.ContainsFunc(warnings, func(w typeset.Warning) bool { return strings.Contains(w.Message, "holds itself") }) {
		t.Errorf("warnings %v, want the drawing that holds itself", warnings)
	}
}

// TestRead_PastTheDepthAcrossParts refuses drawings that name one another in a
// chain, each within the nesting a part may have, all of them together past
// it: a stack that overflows cannot be recovered from.
func TestRead_PastTheDepthAcrossParts(t *testing.T) {
	t.Parallel()
	const (
		nsC    = "http://schemas.openxmlformats.org/drawingml/2006/chart"
		nsCDR  = "http://schemas.openxmlformats.org/drawingml/2006/chartDrawing"
		relUse = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/chartUserShapes"
		groups = 200
		parts  = 6
	)
	frame := func(p, uri, content string) string {
		return `<` + p + `:graphicFrame><` + p + `:nvGraphicFramePr><` + p + `:cNvPr id="6" name="F"/></` + p + `:nvGraphicFramePr><` + p + `:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></` + p + `:xfrm>` +
			`<a:graphic><a:graphicData uri="` + uri + `">` + content + `</a:graphicData></a:graphic></` + p + `:graphicFrame>`
	}
	nest := func(p, body string) string {
		return strings.Repeat(`<`+p+`:grpSp>`, groups) + body + strings.Repeat(`</`+p+`:grpSp>`, groups)
	}
	rels := func(r string) string { return `<Relationships ` + relsNS + `>` + r + `</Relationships>` }
	charts := func(n int) testDeck {
		rel := func(i int) string {
			return fmt.Sprintf(`<Relationship Id="rIdC" Type="%s" Target="../charts/chart%d.xml"/>`, tRelChart, i)
		}
		chart := `<c:chart xmlns:c="` + nsC + `" r:id="rIdC"/>`
		d := testDeck{slides: []testSlide{{tree: frame("p", nsC, chart), rels: rel(0)}}, parts: map[string]string{}}
		for i := range n {
			body, next := "", ""
			if i+1 < n {
				body, next = frame("cdr", nsC, chart), rel(i+1)
			}
			d.parts[fmt.Sprintf("ppt/charts/chart%d.xml", i)] = `<c:chartSpace xmlns:c="` + nsC + `"/>`
			d.parts[fmt.Sprintf("ppt/charts/_rels/chart%d.xml.rels", i)] = rels(fmt.Sprintf(`<Relationship Id="rIdU" Type="%s" Target="../drawings/drawing%d.xml"/>`, relUse, i))
			d.parts[fmt.Sprintf("ppt/drawings/drawing%d.xml", i)] = `<c:userShapes xmlns:c="` + nsC + `" xmlns:cdr="` + nsCDR + `" ` + nsDecl + `><cdr:relSizeAnchor><cdr:from><cdr:x>0</cdr:x><cdr:y>0</cdr:y></cdr:from><cdr:to><cdr:x>1</cdr:x><cdr:y>1</cdr:y></cdr:to>` + nest("cdr", body) + `</cdr:relSizeAnchor></c:userShapes>`
			d.parts[fmt.Sprintf("ppt/drawings/_rels/drawing%d.xml.rels", i)] = rels(next)
		}
		return d
	}
	diagrams := func(n int) testDeck {
		rel := func(i int) string {
			return fmt.Sprintf(`<Relationship Id="rIdDM" Type="http://x/diagramData" Target="../diagrams/data%d.xml"/><Relationship Id="rIdDW" Type="http://x/diagramDrawing" Target="../diagrams/drawing%d.xml"/>`, i, i)
		}
		ids := `<dgm:relIds xmlns:dgm="` + nsDgm + `" r:dm="rIdDM"/>`
		d := testDeck{slides: []testSlide{{tree: frame("p", nsDgm, ids), rels: rel(0)}}, parts: map[string]string{}}
		for i := range n {
			body, next := "", ""
			if i+1 < n {
				body, next = frame("dsp", nsDgm, ids), rel(i+1)
			}
			d.parts[fmt.Sprintf("ppt/diagrams/data%d.xml", i)] = `<dgm:dataModel xmlns:dgm="` + nsDgm + `" ` + nsDecl + `><dgm:extLst><a:ext uri="u"><dsp:dataModelExt xmlns:dsp="` + nsDSP + `" relId="rIdDW"/></a:ext></dgm:extLst></dgm:dataModel>`
			d.parts[fmt.Sprintf("ppt/diagrams/drawing%d.xml", i)] = `<dsp:drawing xmlns:dsp="` + nsDSP + `" ` + nsDecl + `><dsp:spTree>` + nest("dsp", body+`<dsp:sp/>`) + `</dsp:spTree></dsp:drawing>`
			d.parts[fmt.Sprintf("ppt/diagrams/_rels/drawing%d.xml.rels", i)] = rels(next)
		}
		return d
	}
	for _, tc := range []struct {
		name string
		deck testDeck
		deep bool
	}{
		{"charts", charts(parts), true},
		{"fewer charts", charts(parts - 2), false},
		{"diagrams", diagrams(parts), true},
		{"fewer diagrams", diagrams(parts - 2), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, _, end := limits.WithBudget(t.Context(), models.Limits{})
			defer end()
			_, _, _, err := load(ctx, bytes.NewReader(zipFiles(t, deckFiles(tc.deck))), testFonts(t), office.Options{})
			if tc.deep != (err != nil) || tc.deep && limits.Field(err) != "MaxConvertDepth" {
				t.Errorf("error %v, refused %t", err, tc.deep)
			}
		})
	}
}

// TestRead_PastTheMemory stops at a master whose shapes, filled with the
// background of each slide and so read again for every one, the memory budget
// cannot hold, and reads one whose shapes the slides share.
func TestRead_PastTheMemory(t *testing.T) {
	t.Parallel()
	shared := textBox("M", 0, 0, 12700, 12700, `<a:bodyPr/><a:p/>`)
	own := strings.Replace(shared, "<p:sp>", `<p:sp useBgFill="1">`, 1)
	for _, tc := range []struct {
		shape  string
		limit  int64
		refuse bool
	}{{own, 0, false}, {own, 8 << 20, true}, {shared, 8 << 20, false}} {
		d := testDeck{slides: make([]testSlide, 40), masterTree: defaultMasterTree + strings.Repeat(tc.shape, 300)}
		ctx, _, end := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: tc.limit})
		_, _, _, err := load(ctx, bytes.NewReader(zipFiles(t, deckFiles(d))), testFonts(t), office.Options{})
		if refused := err != nil && errors.Is(context.Cause(ctx), limits.ErrMemoryBudget); refused != tc.refuse {
			t.Errorf("limit %d of %.24s: error %v, want it refused: %v", tc.limit, tc.shape, err, tc.refuse)
		}
		end()
	}
}
