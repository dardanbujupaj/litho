package docx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// nestIn nests s in n copies of the markup around it.
func nestIn(before, s, after string, n int) string {
	return strings.Repeat(before, n) + s + strings.Repeat(after, n)
}

// withChunk returns the package of body, whose w:altChunk of the
// relationship rIdC is the DOCX package chunk.
func withChunk(t testing.TB, body string, chunk []byte) []byte {
	t.Helper()
	files := pkgFiles(body, map[string]string{"word/chunk.docx": string(chunk)})
	files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdC" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.docx"/></Relationships>`, 1)
	return zipFiles(t, files)
}

// TestConvert_DepthCountsAcrossParts refuses a chain of imported chunks, each
// in the innermost text box or cell of the one before, that nests its content
// deeper than one part may: no part alone passes the depth, and what they
// nest on the stack is the same.
func TestConvert_DepthCountsAcrossParts(t *testing.T) {
	const depth = 256
	for name, tc := range map[string]struct {
		before, after string
		levels        int
	}{
		"text boxes": {
			`<w:p><w:r><w:pict><v:shape style="width:400pt;height:100pt"><v:textbox><w:txbxContent>`,
			`</w:txbxContent></v:textbox></v:shape></w:pict></w:r></w:p>`, boxLevels,
		},
		"cells": {`<w:tbl><w:tr><w:tc>`, `<w:p/></w:tc></w:tr></w:tbl>`, 1 + cellLevels},
	} {
		t.Run(name, func(t *testing.T) {
			const parts = 3
			boxes := depth / 2 / tc.levels
			chunk := docx(t, `<w:p><w:r><w:t>deep</w:t></w:r></w:p>`, nil)
			for range parts {
				chunk = withChunk(t, nestIn(tc.before, `<w:altChunk r:id="rIdC"/>`, tc.after, boxes), chunk)
			}
			ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertDepth: depth})
			defer done()
			_, err := Convert(ctx, bytes.NewReader(chunk), testFonts(t), office.Options{})
			if limits.Field(err) != "MaxConvertDepth" {
				t.Errorf("Convert: %v, want a refusal that names MaxConvertDepth", err)
			}
		})
	}
}

// diagramOf returns the parts of a diagram whose saved drawing holds n
// shapes of one word each.
func diagramOf(n int) map[string]string {
	var drawing strings.Builder
	drawing.WriteString(`<dsp:drawing xmlns:dsp="http://schemas.microsoft.com/office/drawing/2008/diagram" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><dsp:spTree>`)
	for i := range n {
		fmt.Fprintf(&drawing, `<dsp:sp><dsp:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="127000" cy="63500"/></a:xfrm><a:prstGeom prst="rect"/></dsp:spPr>`+
			`<dsp:txBody><a:bodyPr/><a:p><a:r><a:t>s%d;</a:t></a:r></a:p></dsp:txBody></dsp:sp>`, i)
	}
	drawing.WriteString(`</dsp:spTree></dsp:drawing>`)
	return map[string]string{
		"word/diagrams/data1.xml": `<dgm:dataModel xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><dgm:ptLst/>` +
			`<dgm:extLst><a:ext uri="http://schemas.microsoft.com/office/drawing/2008/diagram"><dsp:dataModelExt xmlns:dsp="http://schemas.microsoft.com/office/drawing/2008/diagram" relId="rIddrawing1"/></a:ext></dgm:extLst></dgm:dataModel>`,
		"word/diagrams/drawing1.xml": drawing.String(),
	}
}

const diagramFrame = `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="5486400" cy="1270000"/><wp:docPr id="1" name="Diagram 1"/>` +
	`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/diagram">` +
	`<dgm:relIds xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram" r:dm="rIddata1"/></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`

// TestDiagram_EveryShape draws every shape of a SmartArt drawing of more than
// any diagram holds.
func TestDiagram_EveryShape(t *testing.T) {
	t.Parallel()
	const shapes = 4_200
	b := build(t, diagramFrame, diagramOf(shapes))
	if n := strings.Count(textOf(b.root), ";"); n != shapes || len(b.d.warnings) != 0 {
		t.Errorf("the text of %d shapes drawn, want %d; warnings %+v", n, shapes, b.d.warnings)
	}
}

// TestDiagram_StopsAtTheRefusal builds no shape of a SmartArt drawing past the
// one the budget refuses.
func TestDiagram_StopsAtTheRefusal(t *testing.T) {
	data := docx(t, diagramFrame, diagramOf(12_000))
	const budget = 128 << 20
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: budget})
	defer done()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Convert(ctx, bytes.NewReader(data), testFonts(t), office.Options{})
	runtime.ReadMemStats(&after)
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Fatalf("Convert: %v, want the budget's refusal", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 2*budget {
		t.Errorf("allocated %d MiB before the refusal", got>>20)
	}
}

// TestStyles_LongChains resolves paragraph and table styles along basedOn
// chains of a thousand styles, each used once: the root's size reaches the
// last, and each style is merged once.
func TestStyles_LongChains(t *testing.T) {
	t.Parallel()
	const n = 1_000
	var styles, body strings.Builder
	styles.WriteString(`<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	for _, typ := range []string{"paragraph", "table"} {
		for i := range n {
			fmt.Fprintf(&styles, `<w:style w:type="%s" w:styleId="%s%d"><w:name w:val="%s%d"/>`, typ, typ, i, typ, i)
			if i > 0 {
				fmt.Fprintf(&styles, `<w:basedOn w:val="%s%d"/></w:style>`, typ, i-1)
				continue
			}
			styles.WriteString(`<w:rPr><w:sz w:val="66"/></w:rPr></w:style>`)
		}
	}
	styles.WriteString(`</w:styles>`)
	for i := range n {
		fmt.Fprintf(&body, `<w:p><w:pPr><w:pStyle w:val="paragraph%d"/></w:pPr><w:r><w:t>p%d;</w:t></w:r></w:p>`, i, i)
	}
	fmt.Fprintf(&body, `<w:tbl><w:tblPr><w:tblStyle w:val="table%d"/></w:tblPr><w:tr><w:tc><w:p><w:r><w:t>cell;</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`, n-1)
	b := build(t, body.String(), map[string]string{"word/styles.xml": styles.String()})
	for _, s := range []string{fmt.Sprintf("p%d;", n-1), "cell;"} {
		if got := runWith(t, b.root, s).Style.FontSize; got != 33 {
			t.Errorf("%q is set in %v points, want the 33 of the root of its style's chain", s, got)
		}
	}
	if got := len(b.d.styles.merged); got > 2*n+2 {
		t.Errorf("%d styles merged, want each of %d at most once", got, 2*n)
	}
}

// TestStyles_ChargeWhatTheyInherit counts the tab stops each merged style
// keeps, its own and its ancestors', and keeps the conditional formats of the
// types Word knows alone.
func TestStyles_ChargeWhatTheyInherit(t *testing.T) {
	t.Parallel()
	const styles, stops = 400, 60
	sheet := styleSheet{byID: map[string]*style{}}
	_, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	sheet.mem = mem
	for i := range styles {
		ppr := &paraProps{}
		for j := range stops {
			ppr.tabs = append(ppr.tabs, tabSpec{stop: css.TabStop{Pos: float64(1 + i*stops + j)}})
		}
		sheet.add(&style{id: fmt.Sprint(i), typ: "paragraph", basedOn: fmt.Sprint(i - 1), ppr: ppr})
	}
	before := mem.Held()
	last := sheet.merge(fmt.Sprint(styles - 1))
	if got := len(last.ppr.tabs); got != styles*stops {
		t.Fatalf("%d tab stops inherited, want %d", got, styles*stops)
	}
	kept := int64(styles*(styles+1)/2*stops) * int64(unsafe.Sizeof(tabSpec{}))
	if got := mem.Held() - before; got < kept {
		t.Errorf("%d bytes charged for %d of tab stops", got, kept)
	}
}

// TestStyles_KeepsKnownConditionsAlone drops the conditional formats of a
// type Word does not know, which no cell would take.
func TestStyles_KeepsKnownConditionsAlone(t *testing.T) {
	t.Parallel()
	var conds strings.Builder
	for i := range 1_000 {
		fmt.Fprintf(&conds, `<w:tblStylePr w:type="made up %d"><w:rPr><w:b/></w:rPr></w:tblStylePr>`, i)
	}
	b := build(t, `<w:p/>`, map[string]string{"word/styles.xml": `<w:styles xmlns:w="` + ooxml.NSW + `"><w:style w:type="table" w:styleId="T"><w:name w:val="T"/>` +
		conds.String() + `<w:tblStylePr w:type="firstRow"><w:rPr><w:b/></w:rPr></w:tblStylePr></w:style></w:styles>`})
	if got := b.d.styles.merge("T").table.cond; len(got) != 1 || got["firstRow"] == nil {
		t.Errorf("%d conditional formats kept, want the first row's", len(got))
	}
}

// chunked returns the package of body with a chunk of the part name holding
// data, of the relationship rIdC.
func chunked(t *testing.T, body, name, data string) []byte {
	t.Helper()
	files := pkgFiles(body, map[string]string{"word/" + name: data})
	files["word/_rels/document.xml.rels"] = strings.Replace(files["word/_rels/document.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdC" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="`+name+`"/></Relationships>`, 1)
	return zipFiles(t, files)
}

// TestAltChunk_ReadOnce reads a chunk once for all its references, prints it
// at each, and refuses the text its references repeat past the budget.
func TestAltChunk_ReadOnce(t *testing.T) {
	const refs = 40
	for name, tc := range map[string]struct{ start, word, end string }{
		"chunk.txt": {"", "word ", ""},
		"chunk.htm": {"<html><body><p>", "word ", "</p></body></html>"},
	} {
		body := strings.Repeat(`<w:altChunk r:id="rIdC"/>`, refs) + `<w:p/>`
		pkg, err := ooxml.Open(t.Context(), chunked(t, body, name, tc.start+tc.word+tc.end))
		if err != nil {
			t.Fatal(err)
		}
		d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
		for _, s := range d.body(d.root) {
			root.Children = append(root.Children, d.sectionNode(s, nil))
		}
		if n := strings.Count(textOf(root), "word"); n != refs || len(d.chunkBodies) != 1 {
			t.Errorf("%s: printed %d times and read %d times, want %d and 1", name, n, len(d.chunkBodies), refs)
		}

		const budget = 64 << 20
		data := chunked(t, body, name, tc.start+strings.Repeat(tc.word, 1<<20)+tc.end)
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: budget})
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err = Convert(ctx, bytes.NewReader(data), testFonts(t), office.Options{})
		runtime.ReadMemStats(&after)
		done()
		if got := after.TotalAlloc - before.TotalAlloc; got > 5*budget/2 {
			t.Errorf("%s: allocated %d MiB before the refusal", name, got>>20)
		}
		if limits.Field(err) != "MaxConvertMemoryBytes" {
			t.Errorf("%s: %d MiB of text printed under a budget of %d: %v, %d held", name, refs*len(tc.word), budget>>20, err, mem.Held())
		}
	}
}

// TestTable_PastAThousandColumns keeps the cells of a row past the columns
// one cell may span.
func TestTable_PastAThousandColumns(t *testing.T) {
	t.Parallel()
	const cells = maxGridSpan + 200
	b := build(t, `<w:tbl><w:tr>`+strings.Repeat(`<w:tc><w:p><w:r><w:t>c;</w:t></w:r></w:p></w:tc>`, cells)+`</w:tr></w:tbl>`, nil)
	if n := strings.Count(textOf(b.root), "c;"); n != cells {
		t.Errorf("%d cells kept, want %d", n, cells)
	}
}

// TestDataBinding_ReadsAPathOnce walks a large store once for the thousands
// of controls that show one of its values.
func TestDataBinding_ReadsAPathOnce(t *testing.T) {
	t.Parallel()
	const nodes, controls = 50_000, 5_000
	const id = "{11111111-2222-3333-4444-555555555555}"
	data := boundPackage(t, strings.Repeat(boundControl(`<w:text/>`, "xmlns:ns0='urn:test'", "/ns0:r[1]/ns0:v[1]", id, "cached"), controls),
		`<r xmlns="urn:test">`+strings.Repeat(`<e/>`, nodes)+`<v>found</v></r>`)
	pkg, err := ooxml.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	for _, s := range d.body(d.root) {
		root.Children = append(root.Children, d.sectionNode(s, nil))
	}
	if n := strings.Count(textOf(root), "found"); d.err != nil || n != controls {
		t.Fatalf("%d controls show the store, want %d; error %v", n, controls, d.err)
	}
	if len(d.bound.values) != 1 || d.storeVisits > 2*nodes {
		t.Errorf("%d bindings read in %d visits, want the one path of every control and one walk", len(d.bound.values), d.storeVisits)
	}
}

// TestDataBinding_ManyPaths finds the nodes of thousands of paths in one
// large store without walking it for each, and picks among the children of an
// indexed element as it does among few.
func TestDataBinding_ManyPaths(t *testing.T) {
	t.Parallel()
	const nodes, controls = 20_000, 2_000
	const id = "{11111111-2222-3333-4444-555555555555}"
	var body, store strings.Builder
	for i := range nodes {
		fmt.Fprintf(&store, `<v%d id="a%d">n%d;</v%d>`, i%(nodes/2), i, i, i%(nodes/2))
	}
	paths := map[string]string{
		"/ns0:r[1]/ns0:v7[2]":             fmt.Sprintf("n%d;", nodes/2+7),
		"/ns0:r[1]/*[name()='v9'][2]":     fmt.Sprintf("n%d;", nodes/2+9),
		"/ns0:r[1]/ns0:v7[@id='a7']":      "n7;",
		"/ns0:r[1]/ns0:v7[@id='a8']":      "cached",
		"/ns0:r[1]/ns0:v7[3]":             "cached",
		"/ns0:r[1]/*[@id='a12']":          "n12;",
		"/ns0:r[1]/*[name()='ns0:v13']":   "n13;",
		"/ns0:r[1]/ns0:v14[@id='a14'][1]": "n14;",
	}
	order := slices.Sorted(maps.Keys(paths))
	for _, p := range order {
		body.WriteString(boundControl(`<w:text/>`, "xmlns:ns0='urn:test'", p, id, "cached"))
	}
	for i := range controls {
		body.WriteString(boundControl(`<w:text/>`, "xmlns:ns0='urn:test'", fmt.Sprintf("/ns0:r[1]/ns0:v%d[1]", i), id, "cached"))
	}
	pkg, err := ooxml.Open(t.Context(), boundPackage(t, body.String(), `<r xmlns="urn:test">`+store.String()+`</r>`))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(context.Background(), pkg, testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range d.body(d.root) {
		for _, n := range role(d.sectionNode(s, nil), "P") {
			got = append(got, textOf(n))
		}
	}
	if d.err != nil || len(got) != len(order)+controls {
		t.Fatalf("%d paragraphs, error %v", len(got), d.err)
	}
	for i, p := range order {
		if got[i] != paths[p] {
			t.Errorf("%s shows %q, want %q", p, got[i], paths[p])
		}
	}
	for i := range controls {
		if want := fmt.Sprintf("n%d;", i); got[len(order)+i] != want {
			t.Fatalf("path %d shows %q, want %q", i, got[len(order)+i], want)
		}
	}
	if d.storeVisits > 6*nodes {
		t.Errorf("%d nodes visited for %d paths in a store of %d", d.storeVisits, controls, nodes)
	}
}

// TestWrapPolygon_ManyPoints wraps text around the box of a drawing whose
// contour has more points than a line reads, and says so.
func TestWrapPolygon_ManyPoints(t *testing.T) {
	t.Parallel()
	polygon := func(points int) *built {
		return build(t, `<w:p><w:r><w:drawing><wp:anchor behindDoc="0"><wp:positionH relativeFrom="column"><wp:posOffset>0</wp:posOffset></wp:positionH>`+
			`<wp:positionV relativeFrom="paragraph"><wp:posOffset>0</wp:posOffset></wp:positionV><wp:extent cx="1270000" cy="1270000"/>`+
			`<wp:wrapTight wrapText="bothSides"><wp:wrapPolygon edited="0"><wp:start x="0" y="0"/>`+strings.Repeat(`<wp:lineTo x="21600" y="10800"/>`, points-1)+`</wp:wrapPolygon></wp:wrapTight>`+
			`<wp:docPr id="1" name="a"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp><wps:spPr><a:prstGeom prst="rect"/></wps:spPr></wps:wsp></a:graphicData></a:graphic>`+
			`</wp:anchor></w:drawing></w:r><w:r><w:t>beside</w:t></w:r></w:p>`, nil)
	}
	followed := func(b *built) bool {
		return len(find(b.root, func(n *layout.Node) bool { return n.Style != nil && len(n.Style.WrapPolygon) > 0 })) > 0
	}
	if b := polygon(maxPolygonPoints); !followed(b) || len(b.d.warnings) != 0 {
		t.Errorf("a contour of %d points followed: %v, warnings %+v", maxPolygonPoints, followed(b), b.d.warnings)
	}
	b := polygon(maxPolygonPoints + 1)
	if followed(b) || len(b.d.warnings) != 1 || b.d.warnings[0].Code != warn.LimitReached || b.d.warnings[0].Effect != warn.Approximated {
		t.Errorf("a longer contour followed: %v, warnings %+v, want the box and one warning", followed(b), b.d.warnings)
	}
}
