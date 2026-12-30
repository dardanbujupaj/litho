package remediation

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// TestRewriteInlineValue_SpellsNoPathOfAValue pins that looking for the file
// specifications to repair allocates nothing for the strings and numbers an
// object holds.
func TestRewriteInlineValue_SpellsNoPathOfAValue(t *testing.T) {
	values := make(ast.PdfArray, 10_000)
	for i := range values {
		values[i] = ast.PdfString("a")
	}
	obj := ast.PdfDict{"Values": values}
	doc := &document.Document{}
	repair := func(int, *treewalk.Path, ast.PdfDict) (ast.PdfObject, bool) { return nil, false }
	if allocs := testing.AllocsPerRun(5, func() { rewriteInlineValue(t.Context(), doc, obj, 1, nil, repair) }); allocs > 20 {
		t.Errorf("%v allocations for an array of %d strings", allocs, len(values))
	}
}
