package mutations

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// TestBakedForm_HoistsEveryStream pins that every stream an appearance built in
// memory nests becomes an object of its own, however deep it lies: a stream
// written inside another object cannot be read back (ISO 32000-1, 7.3.8.1).
func TestBakedForm_HoistsEveryStream(t *testing.T) {
	t.Parallel()
	const nested = 40
	form := ast.PdfStream{Dict: ast.PdfDict{"Subtype": ast.PdfName("Form")}}
	for range nested {
		form = ast.PdfStream{Dict: ast.PdfDict{
			"Subtype":   ast.PdfName("Form"),
			"Resources": ast.PdfDict{"XObject": ast.PdfDict{"F": form}},
		}}
	}
	alloc := writer.NewObjAllocator(0)
	bakedForm(alloc, form, ast.PdfIndirectRef{})
	if got := len(alloc.Pending()); got != nested+1 {
		t.Errorf("%d objects, want %d", got, nested+1)
	}
	for num, obj := range alloc.Pending() {
		stream, _ := obj.(ast.PdfStream)
		resources, _ := stream.Dict["Resources"].(ast.PdfDict)
		forms, _ := resources["XObject"].(ast.PdfDict)
		if _, direct := forms["F"].(ast.PdfStream); direct {
			t.Errorf("object %d still holds a stream", num)
		}
	}
}
