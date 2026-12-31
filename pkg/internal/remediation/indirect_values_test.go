package remediation

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// TestFixPageBoxes_ScalesIndirectNumbers checks that a page written in larger
// units scales what it and its annotations state as references (ISO 32000-1,
// 7.3.10): its own unit, an array, a number and an array within one, and the
// default appearance.
func TestFixPageBoxes_ScalesIndirectNumbers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	doc := userUnitDoc(t, []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 30000] /UserUnit 5 0 R /Annots [4 0 R] >>",
		"<< /Type /Annot /Subtype /FreeText /Rect 6 0 R /InkList [7 0 R [8 0 R 80]] /BS << /W 8 0 R >> /DA 9 0 R >>",
		"2",
		"[40 80 120 160]",
		"[4 8]",
		"4",
		"(/Helv 12 Tf 0 g)",
		"<< /S /Figure /Pg 3 0 R /A 11 0 R >>",
		"<< /O /Layout /BBox 6 0 R /Width 8 0 R >>",
	})
	alloc := writer.NewObjAllocator(doc.HighestObjectNumber(ctx))
	if _, err := fixPageBoxes(ctx, alloc, doc, Options{PreserveContent: true}, nil, "PDF/A-2b"); err != nil {
		t.Fatalf("fixPageBoxes: %v", err)
	}
	page := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 3})
	annot := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 4})
	attrs := liveDictValue(ctx, alloc, doc, resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 10})["A"])
	border := liveDictValue(ctx, alloc, doc, annot["BS"])
	for _, tc := range []struct {
		name string
		got  ast.PdfObject
		want string
	}{
		{"rect", annot["Rect"], "10 20 30 40"},
		{"ink list", annot["InkList"], "[1 2] [1 20]"},
		{"border width", ast.PdfArray{border["W"]}, "1"},
		{"user unit", ast.PdfArray{page["UserUnit"]}, "8"},
		{"default appearance", annot["DA"], "(/Helv 3 Tf 0 g)"},
		{"layout box", attrs["BBox"], "10 20 30 40"},
		{"layout width", ast.PdfArray{attrs["Width"]}, "1"},
	} {
		if got := numbers(tc.got); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// TestRepairGraphicsState_ReadsIndirectEntries checks that a forbidden value
// written as a reference is repaired, and an allowed one kept.
func TestRepairGraphicsState_ReadsIndirectEntries(t *testing.T) {
	t.Parallel()
	doc := userUnitDoc(t, []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		"/Glow", "/Vivid", "1", "/Default",
	})
	alloc := writer.NewObjAllocator(10)
	at := func(n int) ast.PdfIndirectRef { return ast.PdfIndirectRef{ObjectNum: n} }
	repaired, _ := repairGraphicsState(t.Context(), alloc, doc, "GS0",
		ast.PdfDict{"BM": at(3), "RI": at(4), "OPM": at(5), "TR2": at(6)})
	for key, want := range map[ast.PdfName]ast.PdfObject{
		"BM": ast.PdfName("Normal"), "RI": ast.PdfName("RelativeColorimetric"), "OPM": ast.PdfInt(0), "TR2": at(6),
	} {
		if repaired[key] != want {
			t.Errorf("%s = %v, want %v", key, repaired[key], want)
		}
	}
}

// TestRepairs_ReadIndirectEntries checks the transparency and image repairs on
// entries written as references: the opaque state is kept, the translucent one
// and the interpolated image are repaired.
func TestRepairs_ReadIndirectEntries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	open := func() (*document.Document, *writer.ObjAllocator) {
		doc := userUnitDoc(t, []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /ExtGState << /G1 5 0 R /G2 6 0 R >> /XObject << /I0 7 0 R >> >> >>",
			"<< /Length 24 >>\nstream\n/G1 gs /G2 gs /I0 Do    \nendstream",
			"<< /Type /ExtGState /CA 8 0 R /ca 8 0 R >>",
			"<< /Type /ExtGState /BM 9 0 R >>",
			"<< /Type /XObject /Subtype 10 0 R /Interpolate 11 0 R /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /Length 1 >>\nstream\na\nendstream",
			"1", "/Multiply", "/Image", "true",
		})
		return doc, writer.NewObjAllocator(doc.HighestObjectNumber(ctx))
	}

	doc, alloc := open()
	if _, err := fixTransparency(ctx, alloc, doc, Options{}, nil, "PDF/A-1b"); err != nil {
		t.Fatalf("fixTransparency: %v", err)
	}
	if _, rewritten := alloc.Pending()[5]; rewritten {
		t.Error("the opaque state was rewritten")
	}
	if state, _ := alloc.Pending()[6].(ast.PdfDict); state["BM"] != ast.PdfName("Normal") {
		t.Errorf("blend mode %v, want /Normal", state["BM"])
	}

	for name, fix := range map[string]fixer{"graphics": {apply: fixGraphics}, "images": {apply: fixImageIssues}} {
		doc, alloc := open()
		if _, err := fix.apply(ctx, alloc, doc, Options{}, nil, "PDF/A-2b"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if image, _ := alloc.Pending()[7].(ast.PdfStream); image.Dict["Interpolate"] != ast.PdfBool(false) {
			t.Errorf("%s: /Interpolate %v, want false", name, image.Dict["Interpolate"])
		}
	}
}

// TestAppearanceShowsValue_ReadsAnIndirectValue checks that a field value
// written as a reference is compared with what the appearance shows.
func TestAppearanceShowsValue_ReadsAnIndirectValue(t *testing.T) {
	t.Parallel()
	doc := userUnitDoc(t, []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		"(new value)",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 10 10] /Length 21 >>\nstream\nBT (old value) Tj ET \nendstream",
	})
	annot := ast.PdfDict{
		"Subtype": ast.PdfName("Widget"),
		"Ff":      ast.PdfInt(0),
		"V":       ast.PdfIndirectRef{ObjectNum: 3},
		"AP":      ast.PdfDict{"N": ast.PdfIndirectRef{ObjectNum: 4}},
	}
	if appearanceShowsValue(context.Background(), doc, annot) {
		t.Error("the stale appearance was taken for the value")
	}
}
