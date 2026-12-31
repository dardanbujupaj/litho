package mutations

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestScanOutputForTokens_ReadsAnIndirectSubtype checks that the scan tells a
// form XObject and a Type 3 font whose /Subtype is written as a reference (ISO
// 32000-1, 7.3.10), and reads what they draw as content.
func TestScanOutputForTokens_ReadsAnIndirectSubtype(t *testing.T) {
	t.Parallel()
	const kerned = "BT /F1 12 Tf [(SEC) -20 (RET)] TJ ET"
	form := copiesObjects("")
	form[3] = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Annots [5 0 R] >>"
	form[5] = "<< /Type /Annot /Subtype /FreeText /Rect [0 0 100 20] /AP << /N 6 0 R >> >>"
	form[6] = streamObject("/Type /XObject /Subtype 7 0 R /BBox [0 0 100 20]", []byte(kerned))
	form[7] = "/Form"
	if res := scanFor(t, copiesDoc(t, form, nil, ""), "SECRET"); !hasHit(res, 6, "stream") {
		t.Errorf("the form drawing the word was not reported: %+v", res)
	}

	pattern := copiesObjects("")
	pattern[3] = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Pattern << /P0 6 0 R >> >> >>"
	pattern[6] = streamObject("/PatternType 7 0 R /PaintType 1 /TilingType 1 /BBox [0 0 100 20] /XStep 100 /YStep 20", []byte(kerned))
	pattern[7] = "1"
	if res := scanFor(t, copiesDoc(t, pattern, nil, ""), "SECRET"); !hasHit(res, 6, "stream") {
		t.Errorf("the pattern drawing the word was not reported: %+v", res)
	}
}

// TestStagedPage_ReadsIndirectNumbers checks that a page an earlier stage
// queued keeps a /Rotate and a /UserUnit written as references.
func TestStagedPage_ReadsIndirectNumbers(t *testing.T) {
	t.Parallel()
	ctx, doc, alloc := openObjects(t, []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"90",
		"2",
	})
	ref := alloc.Alloc(ast.PdfDict{
		"Type":     ast.PdfName("Page"),
		"Rotate":   ast.PdfIndirectRef{ObjectNum: 4},
		"UserUnit": ast.PdfIndirectRef{ObjectNum: 5},
	})
	dict, _ := alloc.Pending()[ref.ObjectNum].(ast.PdfDict)
	page := stagedPage(ctx, alloc, doc, ref, dict)
	if page.Rotate != 90 || page.UserUnit != 2 {
		t.Errorf("rotation %d, user unit %v, want 90 and 2", page.Rotate, page.UserUnit)
	}
}

// TestRemoveAnnotations_ReadsAnIndirectSubtype checks that the pop-up of a
// removed annotation goes with it when its /Subtype is written as a reference.
func TestRemoveAnnotations_ReadsAnIndirectSubtype(t *testing.T) {
	t.Parallel()
	ctx, doc, alloc := openObjects(t, []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R 5 0 R] >>",
		"<< /Type /Annot /Subtype /Text /Rect [10 10 30 30] /Contents (note) >>",
		"<< /Type /Annot /Subtype 6 0 R /Rect [40 40 90 90] /Parent 4 0 R >>",
		"/Popup",
	})
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		t.Fatalf("ResolvePages: %v", err)
	}
	if _, err := RemoveAnnotations(ctx, alloc, doc, pages[0], []int{0}); err != nil {
		t.Fatalf("RemoveAnnotations: %v", err)
	}
	page, _ := alloc.Pending()[3].(ast.PdfDict)
	left, err := resolveArrayAllocFirst(ctx, alloc, doc, page["Annots"])
	if err != nil {
		t.Fatalf("reading /Annots: %v", err)
	}
	if len(left) != 0 {
		t.Errorf("/Annots = %v, want none", left)
	}
}

// TestAnnotTargetsRemoved_ReadsAnIndirectActionType checks that a link whose
// action states /S as a reference is known to lead to a removed page.
func TestAnnotTargetsRemoved_ReadsAnIndirectActionType(t *testing.T) {
	t.Parallel()
	ctx, doc, _ := openObjects(t, []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"/GoTo",
	})
	target := ast.PdfIndirectRef{ObjectNum: 3}
	annot := ast.PdfDict{
		"Subtype": ast.PdfName("Link"),
		"A": ast.PdfDict{
			"S": ast.PdfIndirectRef{ObjectNum: 4},
			"D": ast.PdfArray{target, ast.PdfName("Fit")},
		},
	}
	if !annotTargetsRemoved(ctx, doc, annot, numbersIn(map[int]bool{3: true})) {
		t.Error("the link to the removed page was kept")
	}
}
