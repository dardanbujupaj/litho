package typography

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// nestForm is a form of [nestPDF]: its content, and its /XObject resources, or
// none when it has no /Resources.
type nestForm struct{ content, xobjects string }

const (
	nestFont = "/Font << /F1 4 0 R >>"
	// nestFirst is the object number of the first form of [nestPDF].
	nestFirst = 6
)

// nestPDF is a page of content that draws forms, the first of them /F.
func nestPDF(page string, forms ...nestForm) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 5 0 R /Resources << /XObject << /F %d 0 R >> %s >> >>", nestFirst, nestFont),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(page), page),
	}
	for _, f := range forms {
		resources := ""
		if f.xobjects != "none" {
			resources = fmt.Sprintf("/Resources << /XObject << %s >> %s >>", f.xobjects, nestFont)
		}
		objs = append(objs, fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 600 700] %s /Length %d >>\nstream\n%s\nendstream", resources, len(f.content), f.content))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF", len(objs)+1, start)
	return b.Bytes()
}

// nestOf is levels forms that each draw the next ten times, the last one leaf.
func nestOf(levels int, leaf string) []nestForm {
	forms := make([]nestForm, levels)
	for i := range forms {
		forms[i] = nestForm{strings.Repeat("/F Do ", 10), fmt.Sprintf("/F %d 0 R", nestFirst+1+i)}
	}
	forms[levels-1] = nestForm{content: leaf}
	return forms
}

// TestFormGlyphsAreHeld pins that the glyphs a form draws are held in the memory
// pool as the page's own are, once for each Do that draws it.
func TestFormGlyphsAreHeld(t *testing.T) {
	t.Parallel()
	const glyphs, draws = 4096, 8
	pool := limits.NewPool(1<<30, 1, nil)
	ctx, release, err := limits.HoldDocuments(limits.ContextWithPool(t.Context(), pool), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	leaf := "BT /F1 12 Tf 9 9 Td (" + strings.Repeat("A", glyphs) + ") Tj ET"
	if _, _, err := runNest(ctx, t, nestPDF(strings.Repeat("/F Do ", draws), nestForm{content: leaf}), models.Limits{}, nil); err != nil {
		t.Fatal(err)
	}
	if held, want := pool.Stats().Held, draws*glyphs*int64(unsafe.Sizeof(models.TextElement{})); held < want {
		t.Errorf("held %d bytes for the glyphs, want %d at least", held, want)
	}
}

// TestDirectFontIsReadOnce pins that a font dictionary the resources hold
// directly is read once for a page, however often Tf selects it, and that no more
// than maxDirectFonts are kept.
func TestDirectFontIsReadOnce(t *testing.T) {
	t.Parallel()
	doc, err := document.NewDocument(t.Context(), bytes.NewReader(nestPDF("")), int64(len(nestPDF(""))), nil)
	if err != nil {
		t.Fatal(err)
	}
	machine := graphics.NewMachine([4]float64{})
	font := func() ast.PdfDict {
		return ast.PdfDict{"Subtype": ast.PdfName("Type1"), "BaseFont": ast.PdfName("Helvetica")}
	}
	resources := ast.PdfDict{"Font": ast.PdfDict{"F1": font(), "F2": font()}}
	first, ref := resolveFontFromResources(t.Context(), doc, machine, resources, "F1")
	if first == nil || ref != FontUnattributable {
		t.Fatalf("font %v, object %d", first, ref)
	}
	if again, _ := resolveFontFromResources(t.Context(), doc, machine, resources, "F1"); again != first {
		t.Error("the font was read again")
	}
	if other, _ := resolveFontFromResources(t.Context(), doc, machine, resources, "F2"); other == nil || other == first {
		t.Error("two dictionaries gave one font")
	}
	for range 2 * maxDirectFonts {
		resources := ast.PdfDict{"Font": ast.PdfDict{"F1": font()}}
		if f, _ := resolveFontFromResources(t.Context(), doc, machine, resources, "F1"); f == nil {
			t.Fatal("no font")
		}
	}
	if n := len(machine.DirectFonts); n > maxDirectFonts {
		t.Errorf("%d fonts kept, want %d at the most", n, maxDirectFonts)
	}
}

// runNest extracts the text of the page of data with the machine set up by with,
// and returns the machine as the walk left it.
func runNest(ctx context.Context, t *testing.T, data []byte, l models.Limits, with func(m *graphics.Machine)) (string, *graphics.Machine, error) {
	t.Helper()
	doc, err := document.NewDocument(t.Context(), bytes.NewReader(data), int64(len(data)), nil, document.WithLimits(l))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := document.ResolveCatalog(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := document.ResolvePages(t.Context(), doc, catalog)
	if err != nil || len(pages) != 1 {
		t.Fatalf("%d pages, %v", len(pages), err)
	}
	ops, err := content.ParsePageContent(t.Context(), doc, pages[0].Dict)
	if err != nil {
		t.Fatal(err)
	}
	machine := graphics.NewMachine([4]float64{0, 0, 612, 792})
	if with != nil {
		with(machine)
	}
	elements, err := ExtractElements(ctx, doc, machine, pages[0], ops)
	var b strings.Builder
	for _, el := range elements {
		b.WriteString(el.Text)
	}
	return b.String(), machine, err
}

// TestRepeatedFormsArePageContent pins that the forms a page draws are counted
// at each drawing and refused past the content a page may hold, and that a
// done context ends the walk before that.
func TestRepeatedFormsArePageContent(t *testing.T) {
	t.Parallel()
	const bound = 100_000
	l := models.Limits{MaxStreamBytes: 4 * bound}
	leaf := "BT /F1 12 Tf (Z) Tj ET"
	text, machine, err := runNest(t.Context(), t, nestPDF("/F Do", nestOf(4, leaf)...), l, nil)
	// Three levels of ten draws of six bytes each, over a thousand leaves, each
	// stream read with an end of line after it.
	want := int64(111*(61+len(drawnInPlace)) + 1000*(len(leaf)+1+len(drawnInPlace)))
	if err != nil || strings.Count(text, "Z") != 1000 || machine.FormContent != want {
		t.Errorf("4 levels: %d glyphs, %v, %d bytes, want 1000 and %d bytes", len(text), err, machine.FormContent, want)
	}
	text, machine, err = runNest(t.Context(), t, nestPDF("/F Do", nestOf(9, leaf)...), l, nil)
	if !errors.Is(err, limits.ErrPageContentTooLarge) || limits.Field(err) != "MaxStreamBytes" || text != "" {
		t.Errorf("9 levels: %d glyphs, %v, want none and an error naming MaxStreamBytes", len(text), err)
	}
	if machine.FormContent > bound+int64(61+len(drawnInPlace)) {
		t.Errorf("9 levels: %d bytes of forms run past a bound of %d", machine.FormContent, bound)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := runNest(ctx, t, nestPDF("/F Do", nestOf(9, leaf)...), l, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("under a done context: %v, want context.Canceled", err)
	}
}

// TestPageGlyphsAreBounded pins that a page showing more glyphs than its machine
// may place is refused, with no more placed than that, and that a page of as
// many is read. Reading a page gives its machine the document's bound.
func TestPageGlyphsAreBounded(t *testing.T) {
	t.Parallel()
	machine := graphics.NewMachine([4]float64{0, 0, 612, 792})
	machine.MaxGlyphs = 3
	var elements []models.TextElement
	if err := processText(t.Context(), "abc", unmappedLigatureFont("abc"), machine, &elements, nil); err != nil || len(elements) != 3 {
		t.Fatalf("%d glyphs, %v, want 3", len(elements), err)
	}
	ctx, end := limits.Whole(t.Context())
	err := processText(ctx, "a", unmappedLigatureFont("abc"), machine, &elements, nil)
	if !errors.Is(err, limits.ErrPageContentTooLarge) || limits.Field(err) != "MaxStreamBytes" || len(elements) != 3 {
		t.Errorf("a glyph past the bound: %d glyphs, %v, want 3 and an error naming MaxStreamBytes", len(elements), err)
	}
	var whole error
	if end(&whole); whole == nil {
		t.Error("the reading that holds the glyphs is not told")
	}

	l := models.Limits{MaxStreamBytes: 1 << 30}
	_, machine, err = runNest(t.Context(), t, nestPDF("/F Do", nestForm{content: "BT /F1 12 Tf (Z) Tj ET"}), l, nil)
	if err != nil || machine.MaxGlyphs != limits.MaxPageGlyphs(l) {
		t.Errorf("a page's machine places %d glyphs at the most, %v, want %d", machine.MaxGlyphs, err, limits.MaxPageGlyphs(l))
	}
}

// TestExtractFormTextOfRepeatedForms pins that the text of a form past the
// content a page may hold is an error, not the empty text of a form that shows
// none.
func TestExtractFormTextOfRepeatedForms(t *testing.T) {
	t.Parallel()
	data := nestPDF("", nestOf(5, "BT /F1 12 Tf (Z) Tj ET")...)
	for budget, past := range map[int64]bool{400_000: true, 40_000_000: false} {
		doc, err := document.NewDocument(t.Context(), bytes.NewReader(data), int64(len(data)), nil, document.WithLimits(models.Limits{MaxStreamBytes: budget}))
		if err != nil {
			t.Fatal(err)
		}
		form, err := document.ResolveStream(t.Context(), doc, ast.PdfIndirectRef{ObjectNum: nestFirst})
		if err != nil {
			t.Fatal(err)
		}
		text, err := ExtractFormText(t.Context(), doc, form, nil)
		if past != errors.Is(err, limits.ErrPageContentTooLarge) || past != (text == "") {
			t.Errorf("a budget of %d: %d glyphs, %v, want an error %t", budget, len(text), err, past)
		}
	}
}

// openWith opens data, a file of [nestPDF], with objects written before its
// trailer. The file loses its startxref, so its objects are found by a scan.
func openWith(t *testing.T, data []byte, objects string) *document.Document {
	t.Helper()
	data = bytes.Replace(data, []byte("trailer\n"), []byte(objects+"trailer\n"), 1)
	data = data[:bytes.LastIndex(data, []byte("startxref"))]
	doc, err := document.NewDocument(t.Context(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// TestResolveFontReadsIndirectNumbers checks the numbers of a font written as
// references (ISO 32000-1, 7.3.10): the first code its widths speak of, the
// width of the codes they do not, and the flags of its descriptor.
func TestResolveFontReadsIndirectNumbers(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	data := bytes.Replace(nestPDF("", nestForm{}), []byte("/BaseFont /Helvetica"),
		[]byte("/BaseFont /Other /FirstChar 90 0 R /LastChar 90 0 R /Widths [700] /FontDescriptor "+
			"<< /Type /FontDescriptor /FontName /Other /Flags 91 0 R /MissingWidth 92 0 R >>"), 1)
	doc := openWith(t, data, "90 0 obj\n65\nendobj\n91 0 obj\n4\nendobj\n92 0 obj\n300\nendobj\n")
	dict, err := document.ResolveDict(ctx, doc, ast.PdfIndirectRef{ObjectNum: 4})
	if err != nil {
		t.Fatalf("ResolveDict: %v", err)
	}
	var font Font
	resolveSimpleFontMetrics(ctx, doc, dict, &font)
	if font.FirstChar != 65 || font.LastChar != 65 || font.MissingWidth != 300 {
		t.Errorf("codes %d to %d, missing width %v; want 65 to 65 and 300", font.FirstChar, font.LastChar, font.MissingWidth)
	}
	if !fontIsSymbolicByFlags(ctx, doc, dict) {
		t.Error("the font was not read as symbolic")
	}
}
