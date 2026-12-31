package typography

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/models"
)

// nestedType3PDF shows, at 100 400 and Tf 10, the glyphs a and b of a Type 3
// font, object 7, whose /FontBBox spans ten of its thousandth-of-an-em
// units. Glyph a shows a Helvetica x two ems right of its origin; glyph b
// shows itself, a cycle the renderer stops only at its nesting bound.
func nestedType3PDF() []byte {
	stream := func(num int, data string) string {
		return strconv.Itoa(num) + " 0 obj\n<< /Length " + strconv.Itoa(len(data)) + " >>\nstream\n" + data + "\nendstream\nendobj\n"
	}
	return []byte("%PDF-1.7\n" +
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n" +
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /T3 7 0 R >> >> /Contents 6 0 R >>\nendobj\n" +
		"4 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n" +
		stream(6, "BT /T3 10 Tf 100 400 Td (ab) Tj ET") +
		"7 0 obj\n<< /Type /Font /Subtype /Type3 /FontBBox [0 0 10 10] /FontMatrix [0.001 0 0 0.001 0 0] " +
		"/CharProcs << /a 8 0 R /b 9 0 R >> /Encoding << /Type /Encoding /Differences [97 /a /b] >> " +
		"/FirstChar 97 /LastChar 98 /Widths [1000 1000] /Resources << /Font << /H 4 0 R /T 7 0 R >> >> >>\nendobj\n" +
		stream(8, "1000 0 d0 BT /H 1000 Tf 2000 0 Td (x) Tj ET") +
		stream(9, "1000 0 d0 BT /T 1000 Tf (b) Tj ET") +
		"trailer\n<< /Size 10 /Root 1 0 R >>\n%%EOF\n")
}

// mutualType3PDF shows one glyph of each of two Type 3 fonts, objects 7 and
// 8, of glyphs glyphs each, every glyph of either showing text in both, so
// that a walk resolving each font again for every glyph that names it costs
// glyphs to the power of its nesting bound.
func mutualType3PDF(glyphs int) []byte {
	var objs, procs, diffs, widths string
	next := 10
	for i := range glyphs {
		name := "g" + strconv.Itoa(i)
		data := "1000 0 d0 0 0 500 500 re f BT /A 1000 Tf <01> Tj /B 1000 Tf <02> Tj ET"
		objs += strconv.Itoa(next) + " 0 obj\n<< /Length " + strconv.Itoa(len(data)) + " >>\nstream\n" + data + "\nendstream\nendobj\n"
		procs += "/" + name + " " + strconv.Itoa(next) + " 0 R "
		diffs += "/" + name + " "
		widths += "1000 "
		next++
	}
	font := func(num int) string {
		return strconv.Itoa(num) + " 0 obj\n<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] " +
			"/CharProcs << " + procs + ">> /Encoding << /Type /Encoding /Differences [1 " + diffs + "] >> " +
			"/FirstChar 1 /LastChar " + strconv.Itoa(glyphs) + " /Widths [" + widths + "] /Resources << /Font << /A 7 0 R /B 8 0 R >> >> >>\nendobj\n"
	}
	body := "BT /A 10 Tf 100 400 Td <01> Tj /B 10 Tf <01> Tj ET"
	return []byte("%PDF-1.7\n" +
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n" +
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /A 7 0 R /B 8 0 R >> >> /Contents 6 0 R >>\nendobj\n" +
		"6 0 obj\n<< /Length " + strconv.Itoa(len(body)) + " >>\nstream\n" + body + "\nendstream\nendobj\n" +
		font(7) + font(8) + objs +
		"trailer\n<< /Size " + strconv.Itoa(next) + " /Root 1 0 R >>\n%%EOF\n")
}

// TestType3MutualFontsResolveOnce bounds the glyphs of two Type 3 fonts that
// show text in each other, 200 glyphs a font. Resolving each font once per
// glyph that names it would take 200^4 resolutions before the nesting bound
// stopped it; the text pass reads only fonts the cache holds, which makes it
// a few resolutions each. The glyphs show themselves, so they paint anywhere
// on the page.
func TestType3MutualFontsResolveOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := mutualType3PDF(200)
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil || len(pages) == 0 {
		t.Fatalf("ResolvePages: %v (%d pages)", err, len(pages))
	}
	ops, err := content.ParsePageContent(ctx, doc, pages[0].Dict)
	if err != nil {
		t.Fatalf("ParsePageContent: %v", err)
	}
	elements, _, _, err := ExtractElementsWithAttribution(ctx, doc, graphics.NewMachine([4]float64{0, 0, 612, 792}), pages[0], ops)
	if err != nil {
		t.Fatalf("ExtractElementsWithAttribution: %v", err)
	}
	if len(elements) != 2 {
		t.Fatalf("got %d elements, want 2", len(elements))
	}
	for _, el := range elements {
		if el.InkBox != [4]float64{0, 0, 612, 792} {
			t.Errorf("glyph ink %v, want the page", el.InkBox)
		}
	}
}

// TestType3GlyphBoundedByTheTextItShows bounds a Type 3 glyph by the text its
// description shows, through the font that text names (ISO 32000-1, 9.6.5),
// not by the font's /FontBBox, and a glyph that shows itself by the clip it
// is shown under, the page.
func TestType3GlyphBoundedByTheTextItShows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := nestedType3PDF()
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil || len(pages) == 0 {
		t.Fatalf("ResolvePages: %v (%d pages)", err, len(pages))
	}
	ops, err := content.ParsePageContent(ctx, doc, pages[0].Dict)
	if err != nil {
		t.Fatalf("ParsePageContent: %v", err)
	}
	elements, _, _, err := ExtractElementsWithAttribution(ctx, doc, graphics.NewMachine([4]float64{0, 0, 612, 792}), pages[0], ops)
	if err != nil {
		t.Fatalf("ExtractElementsWithAttribution: %v", err)
	}
	byText := make(map[string]models.TextElement, len(elements))
	for _, el := range elements {
		byText[el.Text] = el
	}

	// The x sits 2 ems of the nested font right of glyph a's origin, at
	// Tf 1000 in glyph space: 20 points right at Tf 10, about 5 wide, and an
	// em tall, all past the 0.1-point box the font states.
	a := byText["a"].InkBox
	if a[0] > 100.01 || a[2] < 122 || a[2] > 128 || a[3] < 409 || a[3] > 411 {
		t.Errorf("glyph a ink %v, want it to reach the x it shows", a)
	}
	if b := byText["b"].InkBox; b != [4]float64{0, 0, 612, 792} {
		t.Errorf("glyph b ink %v, want the page it may paint anywhere on", b)
	}
}

// nestedType3 returns a page showing a Type 3 glyph levels fonts deep, whose last
// one paints a square at (100, 400), 5 units wide. The fonts find the next in
// resources of their own, or in the page's when scoped is set.
func nestedType3(t *testing.T, levels int, scoped bool) *document.Document {
	t.Helper()
	body := "BT /F0 10 Tf 100 400 Td (a) Tj ET"
	var fonts strings.Builder
	for i := range levels {
		fmt.Fprintf(&fonts, " /F%d %d 0 R", i, 5+i)
	}
	src := "%PDF-1.7\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n" +
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font <<" + fonts.String() + " >> >> /Contents 4 0 R >>\nendobj\n" +
		"4 0 obj\n<< /Length " + strconv.Itoa(len(body)) + " >>\nstream\n" + body + "\nendstream\nendobj\n"
	for i := range levels {
		show := fmt.Sprintf("1000 0 d0 BT /F%d 1000 Tf (a) Tj ET", i+1)
		if i == levels-1 {
			show = "1000 0 d0 0 0 500 500 re f"
		}
		resources := ""
		if !scoped {
			resources = fmt.Sprintf("/Resources << /Font << /F%d %d 0 R >> >>", i+1, 6+i)
		}
		src += fmt.Sprintf("%d 0 obj\n<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] "+
			"/CharProcs << /a %d 0 R >> /Encoding << /Type /Encoding /Differences [97 /a] >> /FirstChar 97 /LastChar 97 /Widths [1000] %s >>\nendobj\n"+
			"%d 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", 5+i, 5+levels+i, resources, 5+levels+i, len(show), show)
	}
	src += "trailer\n<< /Size " + strconv.Itoa(5+2*levels) + " /Root 1 0 R >>\n%%EOF\n"
	doc, err := document.NewDocument(t.Context(), bytes.NewReader([]byte(src)), int64(len(src)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// wantType3Ink checks the ink of the one glyph [nestedType3] shows.
func wantType3Ink(t *testing.T, doc *document.Document, want [4]float64) {
	t.Helper()
	elements, err := scopedType3Elements(doc)
	if err != nil || len(elements) != 1 {
		t.Fatalf("%d elements, %v", len(elements), err)
	}
	for i, v := range elements[0].InkBox {
		if math.Abs(v-want[i]) > 0.01 {
			t.Fatalf("glyph ink %v, want %v", elements[0].InkBox, want)
		}
	}
}

// TestType3GlyphNestedDeep bounds a Type 3 glyph maxType3InkDepth fonts deep,
// which the renderer draws, by the square the last one paints, and one past
// that by the page, at the default limits.
func TestType3GlyphNestedDeep(t *testing.T) {
	t.Parallel()
	for levels, want := range map[int][4]float64{maxType3InkDepth: {100, 400, 105, 405}, maxType3InkDepth + 2: {0, 0, 612, 792}} {
		for _, scoped := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d levels, scoped %t", levels, scoped), func(t *testing.T) {
				t.Parallel()
				wantType3Ink(t, nestedType3(t, levels, scoped), want)
			})
		}
	}
}

// TestType3ScopeCachePastItsCap checks that a font holding maxType3ScopeEntries
// bounds is bounded no more below another glyph, which each such glyph would
// multiply: the page's glyph is bounded by the page.
func TestType3ScopeCachePastItsCap(t *testing.T) {
	t.Parallel()
	for entries, want := range map[int][4]float64{maxType3ScopeEntries - 1: {100, 400, 105, 405}, maxType3ScopeEntries: {0, 0, 612, 792}} {
		t.Run(strconv.Itoa(entries), func(t *testing.T) {
			t.Parallel()
			doc := nestedType3(t, 3, true)
			page := ast.PdfDict{"Font": ast.PdfDict{"F1": ast.PdfIndirectRef{ObjectNum: 6}}}
			font, _ := resolveFontFromResources(t.Context(), doc, nil, page, "F1")
			if font == nil || font.type3ScopeInk == nil {
				t.Fatal("the second font has no glyph to bound where it is shown")
			}
			font.type3ScopeInk.entries = make(map[type3ScopeKey]type3ScopeEntry, entries)
			for i := range entries {
				font.type3ScopeInk.entries[type3ScopeKey{glyph: strconv.Itoa(i)}] = type3ScopeEntry{}
			}
			wantType3Ink(t, doc, want)
		})
	}
}

// TestType3PaintsAnIndirectSubtype places the image a glyph paints when its
// /Subtype is written as a reference (ISO 32000-1, 7.3.10).
func TestType3PaintsAnIndirectSubtype(t *testing.T) {
	t.Parallel()
	doc := openWith(t, nestPDF("", nestForm{}), "90 0 obj\n/Image\nendobj\n")
	image := ast.NewStream(ast.PdfDict{"Subtype": ast.PdfIndirectRef{ObjectNum: 90}}, nil)
	painter := type3Painter{doc: doc, resources: ast.PdfDict{"XObject": ast.PdfDict{"I0": image}}}
	if box, ok := painter.xobjectBox(t.Context(), ast.PdfName("I0")); !ok || box != rectCorners(0, 0, 1, 1) {
		t.Errorf("box %v, %t; want the unit square", box, ok)
	}
}
