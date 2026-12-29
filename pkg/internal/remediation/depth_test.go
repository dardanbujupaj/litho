package remediation

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// TestHasRenderableValue_Chain pins that a value behind references that follow
// one another is read at their end, on no stack to speak of, and that one that
// refers to itself has none.
func TestHasRenderableValue_Chain(t *testing.T) {
	const depth = 200_000
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		"3 0 R",
		"5 0 R",
		"4 0 R",
	}
	first := len(objs) + 1
	for range depth {
		objs = append(objs, fmt.Sprintf("%d 0 R", len(objs)+2))
	}
	objs = append(objs, "(value)")
	doc, _ := newTestDoc(t, walkOrderPDF(objs))
	testlimit.Stack(t, 8<<20, func() {
		for num, want := range map[int]bool{first: true, 3: false, 4: false} {
			if got := hasRenderableValue(context.Background(), doc, ast.PdfIndirectRef{ObjectNum: num}); got != want {
				t.Errorf("object %d renders a value = %v, want %v", num, got, want)
			}
		}
	})
}
