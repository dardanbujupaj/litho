package mutations

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// deepNodes is how many nodes the documents of the depth tests nest, each in
// the one before.
const deepNodes = 100_000

// deepDoc opens a document of one page, object 3, followed by the objects
// before, deepNodes objects written with format, whose operand is the number of
// the object after each, and the objects after. The first of the nested ones is
// object 4+len(before).
func deepDoc(t *testing.T, before []string, format string, after ...string) *document.Document {
	t.Helper()
	objs := append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
	}, before...)
	for range deepNodes {
		objs = append(objs, fmt.Sprintf(format, len(objs)+2))
	}
	doc, _ := newMutationDoc(t, rawPDF(append(objs, after...)))
	return doc
}

// atAnyDepth runs op within the time and the stack a walk of [deepNodes] nodes
// takes when neither grows out of proportion with them.
func atAnyDepth(t *testing.T, op func(ctx context.Context)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	testlimit.Stack(t, 64<<20, func() { op(ctx) })
	if ctx.Err() != nil {
		t.Error("the walk did not end in time")
	}
}

// TestDestinationChains_AnyDepth pins that a destination and an action are
// followed however many objects lead to them, and that a chain leading back to
// itself ends.
func TestDestinationChains_AnyDepth(t *testing.T) {
	first := ast.PdfIndirectRef{ObjectNum: 4}
	page := func(num int) bool { return num == 3 }

	atAnyDepth(t, func(ctx context.Context) {
		doc := deepDoc(t, nil, "<< /D %d 0 R >>", "[3 0 R /Fit]")
		if !destTargetsRemoved(ctx, doc, first, page) {
			t.Error("the destination under a chain of /D names no page")
		}
		if arr := itemDestArray(ctx, doc, first); len(arr) != 2 {
			t.Errorf("the destination under a chain of /D is %v", arr)
		}
	})
	atAnyDepth(t, func(ctx context.Context) {
		doc := deepDoc(t, nil, "<< /D %d 0 R >>", fmt.Sprintf("[%d 0 R /Fit]", 5+deepNodes), "<< /S /P >>")
		if arr := document.ResolveStructDest(ctx, doc, first); len(arr) != 2 {
			t.Errorf("the structure destination under a chain of /D is %v", arr)
		}
	})
	for _, next := range []string{"%d 0 R", "[%[1]d 0 R %[1]d 0 R]"} {
		for _, tt := range []struct {
			last string
			want bool
		}{{"<< /S /URI >>", true}, {"<< /S /GoTo >>", false}} {
			atAnyDepth(t, func(ctx context.Context) {
				doc := deepDoc(t, nil, "<< /S /URI /Next "+next+" >>", tt.last)
				action, err := document.ResolveDict(ctx, doc, first)
				if err != nil {
					t.Fatal(err)
				}
				if got := (&carriedActions{doc: doc, known: make(map[int]bool)}).carried(ctx, action); got != tt.want {
					t.Errorf("/Next %s ending on %s: carried = %v, want %v", next, tt.last, got, tt.want)
				}
			})
		}
	}

	atAnyDepth(t, func(ctx context.Context) {
		doc := deepDoc(t, nil, "<< /D %d 0 R >>", "<< /D 4 0 R >>")
		if destTargetsRemoved(ctx, doc, first, page) || itemDestArray(ctx, doc, first) != nil || document.ResolveStructDest(ctx, doc, first) != nil {
			t.Error("a chain that leads back to itself is a destination")
		}
	})
}

// TestWalkOutline_AnyDepth pins that the walk that prunes and scrubs an outline
// reaches the item under a chain of any depth, and each item once.
func TestWalkOutline_AnyDepth(t *testing.T) {
	for _, format := range []string{
		"<< /First %d 0 R >>",
		"<< /First %[1]d 0 R /Next %[1]d 0 R >>",
		"<< /Next %d 0 R >>",
	} {
		atAnyDepth(t, func(ctx context.Context) {
			doc := deepDoc(t, nil, format, "<< /Title (deep) >>")
			items := 0
			err := walkOutline(ctx, nil, doc, ast.PdfDict{"First": ast.PdfIndirectRef{ObjectNum: 4}}, func(ast.PdfIndirectRef, ast.PdfDict) error {
				items++
				return nil
			})
			if err != nil || items != deepNodes+1 {
				t.Errorf("%s: visited %d items, %v; want %d", format, items, err, deepNodes+1)
			}
		})
	}
}

// TestScrubOutlineTitles_AnyDepth pins that a title quoting a removed text is
// emptied however deep its item nests: one passed over stays readable in the
// output.
func TestScrubOutlineTitles_AnyDepth(t *testing.T) {
	const depth = 1000
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /Outlines 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
	}
	for range depth {
		objs = append(objs, fmt.Sprintf("<< /First %d 0 R >>", len(objs)+2))
	}
	objs = append(objs, "<< /Title (the SECRET plan) >>")
	doc, alloc := newMutationDoc(t, rawPDF(objs))

	scrubbed, err := ScrubOutlineTitles(context.Background(), alloc, doc, []string{"SECRET"})
	if err != nil || len(scrubbed) != 1 || scrubbed[0] != len(objs) {
		t.Errorf("scrubbed %v, %v; want object %d", scrubbed, err, len(objs))
	}
}
