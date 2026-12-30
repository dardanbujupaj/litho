package mutations

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestFormResourceTargets_AnyDepth pins that the images a form can paint are
// found however deep the forms between nest: one passed over would be read as
// painted nowhere, and what a redaction cleared in a copy of it would stay.
func TestFormResourceTargets_AnyDepth(t *testing.T) {
	const image = 4 + deepNodes
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R >>"}
	for i := range deepNodes {
		dict := fmt.Sprintf("/Subtype /Form /Resources << /XObject << /F %d 0 R >> >>", 5+i)
		objs = append(objs, "<< "+dict+" /Length 0 >>\nstream\n\nendstream")
	}
	objs = append(objs, "<< /Subtype /Image /Length 0 >>\nstream\n\nendstream")
	doc, alloc := newMutationDoc(t, rawPDF(objs))
	atAnyDepth(t, func(ctx context.Context) {
		resources := ast.PdfDict{"XObject": ast.PdfDict{"F": ast.PdfIndirectRef{ObjectNum: 4}}}
		got, err := formResourceTargets(ctx, alloc, doc, resources, map[int]bool{image: true})
		if err != nil || !slices.Equal(got, []int{image}) {
			t.Errorf("targets %v, error %v, want the image at %d", got, err, image)
		}
	})
}
