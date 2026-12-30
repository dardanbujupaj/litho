package compliance

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/models"
)

// TestReadToUnicode_OneReadingForTheRun checks that every rule reading a
// /ToUnicode program takes the reading the document's CMap cache holds. The
// second document's program maps nothing, and is given the reading the first
// document's run kept: a rule that parses the program for itself finds every
// code unmapped. The base a /UseCMap names is kept the same way.
func TestReadToUnicode_OneReadingForTheRun(t *testing.T) {
	t.Parallel()

	const programNum, baseNum = 6, 7
	program := func(entries, dict string) string {
		return exponentStream(dict, "/CIDInit /ProcSet findresource begin begincmap 1 begincodespacerange <00> <FF> endcodespacerange "+entries+" endcmap end")
	}
	build := func(entries, base string) *document.Document {
		page := "BT /F1 12 Tf 10 10 Td (abc) Tj ET"
		doc, _ := objsDocPDF(t,
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
			exponentStream("", page),
			fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /Custom /Encoding << /Differences [97 /g1 /g2 /g3] >> /ToUnicode %d 0 R >>", programNum),
			program(entries, fmt.Sprintf("/UseCMap %d 0 R", baseNum)),
			program(base, ""),
		)
		return doc
	}
	messages := func(doc *document.Document, profile models.PDFAProfile) []string {
		t.Helper()
		violations, err := ValidatePDFA(context.Background(), doc, profile)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		var out []string
		for _, v := range violations {
			out = append(out, v.Error())
		}
		return out
	}

	const profile = models.PDFA2a
	mapped := build("1 beginbfchar <61> <0000> endbfchar", "1 beginbfchar <62> <E000> endbfchar")
	want := messages(mapped, profile)
	unmapped := build("", "")
	if slices.Equal(messages(unmapped, profile), want) {
		t.Fatal("the two programs raise the same violations, so the test proves nothing")
	}
	unmapped = build("", "")
	for _, num := range []int{programNum, baseNum} {
		reading, ok := mapped.CachedCMap(num, document.CMapVariantValidation)
		if !ok {
			t.Fatalf("the run left no reading of CMap %d in the document's cache", num)
		}
		unmapped.SetCachedCMap(num, document.CMapVariantValidation, reading, 1)
	}
	if got := messages(unmapped, profile); !slices.Equal(got, want) {
		t.Errorf("violations read from the cached CMaps = %q, want %q", got, want)
	}
	if _, ok := mapped.CachedCMap(programNum, document.CMapVariantText); ok {
		t.Error("validation stored its reading where text extraction looks for its own")
	}
}
