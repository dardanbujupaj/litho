package mutations

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestSharedChains_ReadOnce pins that a chain [deepNodes] objects long costs
// its length once, not once for each of as many items that lead to it: a file
// of a few megabytes holds both, and their product takes hours.
func TestSharedChains_ReadOnce(t *testing.T) {
	first := ast.PdfIndirectRef{ObjectNum: 4}
	// each calls op as many times as the chain has objects.
	each := func(ctx context.Context, op func() bool, what string) {
		for range deepNodes {
			found := op()
			if ctx.Err() != nil {
				return
			}
			if !found {
				t.Errorf("%s: the end of the chain was not found", what)
				return
			}
		}
	}

	atAnyDepth(t, func(ctx context.Context) {
		doc := deepDoc(t, nil, "<< /D %d 0 R >>", "[3 0 R /Fit]")
		each(ctx, func() bool {
			return destTargetsRemoved(ctx, doc, first, func(num int) bool { return num == 3 })
		}, "/D to a page")
	})
	atAnyDepth(t, func(ctx context.Context) {
		doc := deepDoc(t, nil, "<< /D %d 0 R >>", fmt.Sprintf("[%d 0 R /Fit]", 5+deepNodes), "<< /S /P >>")
		each(ctx, func() bool { return document.ResolveStructDest(ctx, doc, first) != nil }, "/D to an element")
	})
	for _, end := range []struct {
		last string
		want bool
	}{{"<< /S /URI >>", true}, {"<< /S /GoTo >>", false}} {
		atAnyDepth(t, func(ctx context.Context) {
			doc := deepDoc(t, nil, "<< /S /URI /Next %d 0 R >>", end.last)
			actions := &carriedActions{doc: doc, known: make(map[int]bool)}
			each(ctx, func() bool {
				return actions.carried(ctx, ast.PdfDict{"S": ast.PdfName("URI"), "Next": first}) == end.want
			}, "/Next to "+end.last)
		})
	}
}

// TestCarriedActions_SharedParts pins the answer for actions that share a part
// of their /Next with others asked about before, in any order: an action is
// carried only when all it leads to are.
func TestCarriedActions_SharedParts(t *testing.T) {
	t.Parallel()

	doc, _ := newMutationDoc(t, rawPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /S /URI >>",  // 4: carried
		"<< /S /Hide >>", // 5: not
		"<< /S /URI /Next [4 0 R 7 0 R 5 0 R] >>", // 6: not, through 5
		"<< /S /URI /Next 6 0 R >>",               // 7: not, back to 6
		"<< /S /URI /Next 9 0 R >>",               // 8: carried, a ring with 9
		"[8 0 R 4 0 R]",
		"<< /S /URI /Next [[4 0 R]] >>", // 10: not, an array is no action
		"<< /S /URI /Next null >>",      // 11: carried
	}))
	want := map[int]bool{4: true, 5: false, 6: false, 7: false, 8: true, 10: false, 11: true}
	for _, order := range [][]int{{4, 5, 6, 7, 8, 10, 11}, {11, 10, 8, 7, 6, 5, 4}, {7, 6, 8, 4, 5, 10, 11}} {
		actions := &carriedActions{doc: doc, known: make(map[int]bool)}
		for _, num := range order {
			got := actions.carried(context.Background(), ast.PdfDict{"S": ast.PdfName("URI"), "Next": ast.PdfIndirectRef{ObjectNum: num}})
			if got != want[num] {
				t.Errorf("order %v: an action leading to object %d carried = %v, want %v", order, num, got, want[num])
			}
		}
	}
}
