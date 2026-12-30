package compliance

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/models"
)

// TestReadContentStream_OneReadingForTheRun checks that every walk entering a
// form takes the reading the document's form cache holds. The second document
// draws an empty form, and is given the reading the first document's run kept:
// a walk that decodes the form for itself finds nothing in it, and the
// violations it raises on the first document go missing.
func TestReadContentStream_OneReadingForTheRun(t *testing.T) {
	t.Parallel()

	const formNum = 5
	build := func(form string) *document.Document {
		page := "q /Fm Do Q"
		doc, _ := objsDocPDF(t,
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /Fm 5 0 R >> >> >>",
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(page), page),
			fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /Font << /F1 6 0 R >> >> /Length %d >>\nstream\n%s\nendstream", len(form), form),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		)
		return doc
	}
	form := "1 0 0 rg BT /F1 12 Tf 10 10 Td (a) Tj ET " +
		"/Span << /ActualText (b) >> BDC 0 0 10 10 re f EMC /Span << /Lang (en_US) >> BDC EMC"

	for _, tc := range []struct {
		name     string
		validate func(context.Context, *document.Document) ([]error, error)
		walks    []Rule // one rule each walk answers for
	}{
		{"PDF/UA-1", func(ctx context.Context, doc *document.Document) ([]error, error) {
			return ValidatePDFUA(ctx, doc, models.PDFUA1)
		}, []Rule{Rule_14289_1_7_1_t03, Rule_14289_1_7_2_t29, Rule_14289_1_7_2_t30, Rule_14289_1_7_2_t34, Rule_14289_1_7_21_4_1_t01}},
		{"PDF/A-2b", func(ctx context.Context, doc *document.Document) ([]error, error) {
			return ValidatePDFA(ctx, doc, models.PDFA2b)
		}, []Rule{Rule_19005_2_6_2_4_3_t02, Rule_19005_2_6_2_11_4_1_t01}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			messages := func(doc *document.Document) []string {
				t.Helper()
				violations, err := tc.validate(ctx, doc)
				if err != nil {
					t.Fatalf("validate: %v", err)
				}
				var out []string
				for _, v := range violations {
					out = append(out, v.Error())
				}
				return out
			}

			drawn := build(form)
			want := messages(drawn)
			violations, err := tc.validate(ctx, drawn)
			if err != nil {
				t.Fatalf("validate: %v", err)
			}
			for _, rule := range tc.walks {
				if !slices.ContainsFunc(violations, func(e error) bool { v, ok := e.(Violation); return ok && v.Rule == rule }) {
					t.Errorf("the form raises no violation of %s t%d, want one", rule.Clause, rule.TestNumber)
				}
			}
			reading, ok := drawn.CachedFormContent(formNum, document.FormVariantValidation)
			if !ok {
				t.Fatal("the run left no reading of the form in the document's form cache")
			}
			if _, ok := drawn.CachedFormContent(formNum, document.FormVariantValidationWhole); ok {
				t.Error("a run that reads streams as veraPDF does kept a whole reading")
			}

			empty := build("")
			empty.SetCachedFormContent(formNum, document.FormVariantValidation, reading, 1)
			if got := messages(empty); !slices.Equal(got, want) {
				t.Errorf("violations read from the cached form = %q, want %q", got, want)
			}
		})
	}
}

// TestReadContentStream_WholeReadingsApart checks that a run under
// [content.WithWholeStreams] reads past the stray bracket where veraPDF stops,
// whichever of the two readings of the form came first.
func TestReadContentStream_WholeReadingsApart(t *testing.T) {
	t.Parallel()

	const source = "q ] Q"
	for _, wholeFirst := range []bool{false, true} {
		doc, _ := objsDocPDF(t,
			"<< /Type /Catalog >>",
			fmt.Sprintf("<< /Type /XObject /Subtype /Form /Length %d >>\nstream\n%s\nendstream", len(source), source),
		)
		counts := make(map[bool]int)
		for _, whole := range []bool{wholeFirst, !wholeFirst} {
			ctx := context.Background()
			if whole {
				ctx = content.WithWholeStreams(ctx)
			}
			ref := ast.PdfIndirectRef{ObjectNum: 2}
			stream, err := document.ResolveStream(ctx, doc, ref)
			if err != nil {
				t.Fatalf("ResolveStream: %v", err)
			}
			reading, reads, err := readContentStream(ctx, doc, ref, stream)
			if err != nil || !reads {
				t.Fatalf("readContentStream(whole %t) = reads %t, %v", whole, reads, err)
			}
			counts[whole] = len(reading.ops)
		}
		if counts[false] != 1 || counts[true] != 2 {
			t.Errorf("whole first %t: %d operations as veraPDF reads and %d whole, want 1 and 2", wholeFirst, counts[false], counts[true])
		}
	}
}
