package mutations

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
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
	atAnyDepth(t, func(ctx context.Context) {
		roles, kids := ast.PdfDict{}, ast.PdfArray{}
		for i := range deepNodes {
			roles[ast.PdfName(fmt.Sprintf("R%d", i))] = ast.PdfName(fmt.Sprintf("R%d", i+1))
			kids = append(kids, ast.PdfDict{"S": ast.PdfName("R0")})
		}
		doc := deepDoc(t, nil, "%d")
		if found := rootDocument(ctx, nil, doc, ast.PdfDict{"RoleMap": roles, "K": kids}); found.ObjectNum != 0 {
			t.Errorf("rootDocument = %v, want none", found)
		}
	})
	atAnyDepth(t, func(ctx context.Context) {
		// Every article names the one ring, whose last bead is on page 3.
		doc := deepDoc(t, nil, "<< /P 1 0 R /N %d 0 R >>", "<< /P 3 0 R /N 4 0 R >>")
		threads := ast.PdfArray{}
		for range deepNodes {
			threads = append(threads, ast.PdfDict{"F": first})
		}
		alloc := writer.NewObjAllocator(doc.HighestObjectNumber(ctx))
		pruneArticleBeads(ctx, alloc, doc, ast.PdfDict{"Threads": threads}, map[int]bool{3: true})
		last, _ := alloc.Pending()[3+deepNodes].(ast.PdfDict)
		if last["N"] != first {
			t.Errorf("the last bead kept leads to %v, want %v", last["N"], first)
		}
	})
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

// TestPruneArticleBeads_SharedRing pins what a second article keeps when its
// beads lead into the ring of the first: no bead left names the removed page,
// or a bead that does.
func TestPruneArticleBeads_SharedRing(t *testing.T) {
	t.Parallel()

	ref := func(num int) ast.PdfIndirectRef { return ast.PdfIndirectRef{ObjectNum: num} }
	doc, alloc := newMutationDoc(t, rawPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /P 4 0 R /N 6 0 R /V 7 0 R >>", // 5 to 7: a ring, 6 on the removed page
		"<< /P 3 0 R /N 7 0 R /V 5 0 R >>",
		"<< /P 4 0 R /N 5 0 R /V 6 0 R >>",
		"<< /P 4 0 R /N 6 0 R >>", // 8 leads into it
		"<< /F 5 0 R >>",
		"<< /F 7 0 R >>",
		"<< /F 6 0 R >>",
		"<< /F 8 0 R >>",
	}))
	pruneArticleBeads(context.Background(), alloc, doc,
		ast.PdfDict{"Threads": ast.PdfArray{ref(9), ref(10), ref(11), ref(12)}}, map[int]bool{3: true})
	first := func(num int) ast.PdfObject {
		if thread, ok := alloc.Pending()[num].(ast.PdfDict); ok {
			return thread["F"]
		}
		return nil // As the file holds it.
	}
	if first(10) != nil || first(11) != ref(5) || first(12) != ref(8) {
		t.Errorf("the articles open on %v, %v and %v", first(10), first(11), first(12))
	}
	for num, next := range map[int]int{5: 7, 7: 5, 8: 8} {
		bead, _ := alloc.Pending()[num].(ast.PdfDict)
		if bead["N"] != ref(next) {
			t.Errorf("bead %d leads to %v, want %v", num, bead["N"], ref(next))
		}
	}
}
