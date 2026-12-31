package mutations

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// doubledKidsChainLen is deep enough that an unguarded walk cannot finish. Each
// node names its single child twice, so a walk without a visited set follows
// 2^(n-1) paths: at 30 that is more than half a billion.
const doubledKidsChainLen = 30

// doubledKidsTreePDF builds a name tree whose every node lists the same child
// twice, a chain of depth doubledKidsChainLen: only a visited set keeps the
// walk linear.
//
// Object 5 is the root of the chain and object 4 is the value its leaf maps to.
func doubledKidsTreePDF() []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /Type /Annot /Subtype /Link >>",
	}
	for i := range doubledKidsChainLen {
		objNum := 5 + i
		if i == doubledKidsChainLen-1 {
			objs = append(objs, "<< /Names [(a) 4 0 R] >>")
			continue
		}
		next := objNum + 1
		objs = append(objs, fmt.Sprintf("<< /Kids [%d 0 R %d 0 R] >>", next, next))
	}

	return rawPDF(objs)
}

// rawPDF writes objs as the objects 1 and up of a document rooted at the first.
func rawPDF(objs []string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs)+1)
	for i, o := range objs {
		offs[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(objs)+1, xref)
	return buf.Bytes()
}

// TestPruneDestNameTree_DoubledKidsStayLinear pins that the walk visits each
// node once instead of following every path through it.
//
// A name tree is a strict tree (ISO 32000-1, 7.9.6), so a /Kids entry reached
// twice is malformed. The walk fans out, and this chain costs 2^29 traversals
// without the guard. The output is identical either way, since each kid is
// written back at its own index, which is why only the running time can show
// the difference.
func TestPruneDestNameTree_DoubledKidsStayLinear(t *testing.T) {
	t.Parallel()

	doc, alloc := newMutationDoc(t, doubledKidsTreePDF())
	ctx := context.Background()
	keepEverything := dropWhen(func(ast.PdfObject) bool { return false })

	done := make(chan struct{})
	go func() {
		pruneDestNameTree(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 5}, keepEverything)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("pruneDestNameTree did not finish: a doubled /Kids is being walked along every path")
	}
}

// TestPruneParentTree_DoubledKidsStayLinear pins the same property for the
// /ParentTree walk, which descends /Kids the same way and under the same bound.
func TestPruneParentTree_DoubledKidsStayLinear(t *testing.T) {
	t.Parallel()

	doc, alloc := newMutationDoc(t, doubledKidsTreePDF())
	ctx := context.Background()
	prune := newStructPrune(alloc, doc, func(ast.PdfIndirectRef) bool { return false }, nil, false)

	done := make(chan struct{})
	go func() {
		prune.parentTree(ctx, ast.PdfIndirectRef{ObjectNum: 5})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the /ParentTree prune did not finish: a doubled /Kids is being walked along every path")
	}
}

// TestNameTreeWalks_AnyDepth pins that the walks that read, collect and filter
// the /Names or /Nums of a tree reach the leaf under a chain of nodes of any
// depth, on a goroutine stack the depth does not set.
func TestNameTreeWalks_AnyDepth(t *testing.T) {
	const depth = 100_000
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /Type /Filespec /F (a) >>",
	}
	for i := range depth {
		objs = append(objs, fmt.Sprintf("<< /Kids [%[1]d 0 R %[1]d 0 R] >>", 6+i))
	}
	objs = append(objs, "<< /Names [(a) 4 0 R] /Nums [7 4 0 R] >>")
	root := ast.PdfIndirectRef{ObjectNum: 5}
	leaf := 5 + depth

	for _, tt := range []struct {
		name string
		run  func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) (int, bool)
	}{
		{"attachments", func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) (int, bool) {
			var entries []EFEntry
			cut := CollectEmbeddedFileEntries(ctx, alloc, doc, root, &entries)
			return len(entries), cut
		}},
		{"parent tree", func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) (int, bool) {
			entries, _, ok := readParentTree(ctx, alloc, doc, root)
			return len(entries), !ok
		}},
		{"destinations", func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) (int, bool) {
			gone := dropWhen(func(ast.PdfObject) bool { return true })
			_, _, cut := pruneDestNameTree(ctx, alloc, doc, root, gone)
			queued, _ := alloc.Pending()[leaf].(ast.PdfDict)
			if names, _ := queued["Names"].(ast.PdfArray); queued == nil || len(names) != 0 {
				return 0, cut
			}
			return 1, cut
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc, alloc := newMutationDoc(t, rawPDF(objs))
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			testlimit.Stack(t, 8<<20, func() {
				if n, cut := tt.run(ctx, alloc, doc); cut || n != 1 {
					t.Errorf("reached %d entries, cut short %v; want 1 and false", n, cut)
				}
			})
		})
	}
}
