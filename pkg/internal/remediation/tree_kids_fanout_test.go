package remediation

import (
	"context"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestWalkLiveNameTree_SharedKidsArrayFanOut pins that the remediation walk of
// the EmbeddedFiles name tree visits a /Kids array written as an object of its
// own once, so direct nodes that name it again cannot fan out 2^depth, and that
// it still reaches the leaf beside them.
func TestWalkLiveNameTree_SharedKidsArrayFanOut(t *testing.T) {
	t.Parallel()
	doc, alloc := newTestDoc(t, buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R /Names << /EmbeddedFiles 4 0 R >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"<< /Kids 5 0 R >>",
		"[<< /Kids 5 0 R >> << /Kids 5 0 R >> << /Names [(k) 6 0 R] >>]",
		"<< /Type /Filespec /F (a.txt) /UF (a.txt) >>",
	))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var values []string
	walkLiveNameTree(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 4}, func(value ast.PdfObject) {
		values = append(values, value.String())
	})
	if ctx.Err() != nil {
		t.Fatal("the walk did not end before the deadline")
	}
	if len(values) != 1 || values[0] != "6 0 R" {
		t.Errorf("values = %v, want the leaf's one, 6 0 R", values)
	}
}
