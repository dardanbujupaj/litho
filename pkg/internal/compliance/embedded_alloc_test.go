package compliance

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestDirectFileSpecsIn_SpellsNoPathOfAValue pins that looking for the file
// specifications of an object allocates nothing for the strings and numbers it
// holds. A path for each took 64 bytes, over the strings themselves, in an array
// of millions.
func TestDirectFileSpecsIn_SpellsNoPathOfAValue(t *testing.T) {
	values := make(ast.PdfArray, 10_000)
	for i := range values {
		values[i] = ast.PdfString("a")
	}
	obj := ast.PdfDict{"Values": values}
	doc := &document.Document{}
	if allocs := testing.AllocsPerRun(5, func() { directFileSpecsIn(t.Context(), doc, obj, 1, nil) }); allocs > 20 {
		t.Errorf("%v allocations for an array of %d strings", allocs, len(values))
	}
}
