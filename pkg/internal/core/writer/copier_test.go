package writer

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// copierDoc opens a document of the objects 1 to n, the first its catalog.
func copierDoc(t *testing.T, objs []string) *document.Document {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for i, obj := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xrefAt := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefAt)
	src := b.Bytes()

	doc, err := document.NewDocument(context.Background(), bytes.NewReader(src), int64(len(src)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// TestCopier_MapToStandsAnObjectIn pins that a source object mapped to an
// output object is never copied: every reference to it the copier meets is
// rewritten to the output object, and the objects it references stay
// uncopied too.
func TestCopier_MapToStandsAnObjectIn(t *testing.T) {
	t.Parallel()
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		// 3 references 4, which references 5: mapping 4 cuts 5 off.
		"<< /Parent 4 0 R >>",
		"<< /Next 5 0 R >>",
		"<< /Leaf true >>",
	}
	ctx := context.Background()
	doc := copierDoc(t, objs)
	alloc := NewObjAllocator(0)
	standIn := alloc.Alloc(ast.PdfDict{"StandIn": ast.PdfBool(true)})
	copier := NewCopier(doc, alloc)
	copier.MapTo(4, standIn)

	copied, err := copier.CopyRef(ctx, ast.PdfIndirectRef{ObjectNum: 3})
	if err != nil {
		t.Fatalf("CopyRef: %v", err)
	}
	dict, ok := alloc.Pending()[copied.ObjectNum].(ast.PdfDict)
	if !ok {
		t.Fatalf("the copy of object 3 is %T, want a dictionary", alloc.Pending()[copied.ObjectNum])
	}
	if got := dict["Parent"]; got != standIn {
		t.Errorf("/Parent = %v, want the stand-in %v", got, standIn)
	}
	if got := len(alloc.Pending()); got != 2 {
		t.Errorf("the output holds %d objects, want 2: the stand-in and the copy of object 3", got)
	}
}

// TestCopier_DepthCostsBoundedStack pins that a chain of references, whose
// length the file sets, is copied whole on a stack of a few megabytes, whether
// an array holds the next reference or the object is the reference itself, and
// through both ways into the copier.
func TestCopier_DepthCostsBoundedStack(t *testing.T) {
	const depth = 100_000
	for _, link := range []string{"[%d 0 R]", "<< /Next %d 0 R >>", "%d 0 R"} {
		t.Run(link, func(t *testing.T) {
			objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>"}
			first := ast.PdfIndirectRef{ObjectNum: len(objs) + 1}
			for range depth {
				objs = append(objs, fmt.Sprintf(link, len(objs)+2))
			}
			objs = append(objs, "(end)")
			doc := copierDoc(t, objs)
			ctx := context.Background()
			for _, enter := range []func(*Copier) (ast.PdfObject, error){
				func(c *Copier) (ast.PdfObject, error) { return c.CopyRef(ctx, first) },
				func(c *Copier) (ast.PdfObject, error) { return c.CopyObject(ctx, ast.PdfArray{first}) },
			} {
				alloc := NewObjAllocator(0)
				testlimit.Stack(t, 32<<20, func() {
					obj, err := enter(NewCopier(doc, alloc))
					if err != nil {
						t.Fatal(err)
					}
					levels := 0
					for ; obj != ast.PdfString("end"); levels++ {
						switch v := obj.(type) {
						case ast.PdfArray:
							obj = v[0]
						case ast.PdfDict:
							obj = v["Next"]
						case ast.PdfIndirectRef:
							obj = alloc.Pending()[v.ObjectNum]
						default:
							t.Fatalf("the copy ends on %v after %d levels", obj, levels)
						}
					}
				})
				if got := len(alloc.Pending()); got != depth+1 {
					t.Errorf("the output holds %d objects, want %d", got, depth+1)
				}
			}
		})
	}
}
