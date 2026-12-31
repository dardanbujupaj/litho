package mutations

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// deepNodes is how many nodes the documents of the depth tests nest, each in
// the one before.
var deepNodes = func() int {
	if raceEnabled {
		return 20_000
	}
	return 100_000
}()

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

// TestStructWalks_AnyDepth pins that the walks of the structure tree that build
// nothing on the elements below reach the last one of a chain of any depth, on a
// goroutine stack the depth does not set.
func TestStructWalks_AnyDepth(t *testing.T) {
	first := ast.PdfIndirectRef{ObjectNum: 4}
	last := ast.PdfIndirectRef{ObjectNum: 4 + deepNodes}
	for _, format := range []string{
		"<< /S /Div /K %d 0 R >>",
		"<< /S /Div /K [%[1]d 0 R %[1]d 0 R] >>",
	} {
		doc := deepDoc(t, nil, format, "<< /S /Link /Pg 3 0 R /K [7 << /Type /OBJR /Obj 1 0 R >>] >>")
		for _, tt := range []struct {
			name string
			run  func(ctx context.Context) bool
		}{
			{"object reference owners", func(ctx context.Context) bool {
				owners := make(map[int][]ast.PdfIndirectRef)
				collectObjectRefOwners(ctx, nil, doc, first, owners)
				return len(owners[1]) == 1 && owners[1][0] == last
			}},
			{"names", func(ctx context.Context) bool {
				return elementNames(ctx, nil, doc, first).types["Link"]
			}},
			{"page targets", func(ctx context.Context) bool {
				return StructPageTargets(ctx, AllocResolver(ctx, writer.NewObjAllocator(0), doc), first)[3] == first
			}},
			{"marked content", func(ctx context.Context) bool {
				page := &document.Page{Ref: ast.PdfIndirectRef{ObjectNum: 3}}
				owners := structElementsByMCID(ctx, nil, doc, ast.PdfDict{"K": first}, page)[7]
				return len(owners) == 1 && owners[0] == last
			}},
			{"first page", func(ctx context.Context) bool {
				out := &structOutput{alloc: writer.NewObjAllocator(0), target: doc}
				at, found := out.firstPage(ctx, first, map[int]int{3: 5})
				return found && at == 5
			}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				atAnyDepth(t, func(ctx context.Context) {
					if !tt.run(ctx) {
						t.Errorf("/K %s: the last element was not reached", format)
					}
				})
			})
		}
	}
}

// TestStructPrune_ReachesThroughLinks pins that the prune follows a chain of
// elements reached only from one another's /Ref or /P to its end, in a time that
// grows with its length: the last one names a page that goes.
func TestStructPrune_ReachesThroughLinks(t *testing.T) {
	last := 4 + deepNodes
	for _, tt := range []struct {
		name, format string
		settle       func(p *structPrune) func(context.Context, int)
	}{
		{"Ref", "<< /S /P /Ref [%d 0 R] >>", func(p *structPrune) func(context.Context, int) { return p.refs }},
		{"P", "<< /S /P /P %d 0 R >>", func(p *structPrune) func(context.Context, int) {
			return func(ctx context.Context, num int) { p.climbParent(ctx, num, ast.PdfIndirectRef{}) }
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := deepDoc(t, nil, tt.format, "<< /S /P /Pg 3 0 R /K 0 >>")
			alloc := writer.NewObjAllocator(last + 1)
			atAnyDepth(t, func(ctx context.Context) {
				p := newStructPrune(alloc, doc, func(ref ast.PdfIndirectRef) bool { return ref.ObjectNum == 3 }, nil, true)
				p.subtree(ctx, ast.PdfIndirectRef{ObjectNum: 4})
				p.settle(ctx, tt.settle(p))
				if v, reached := p.memo[last]; !reached || !v.drop {
					t.Errorf("the last element: reached %v, dropped %v; want both", reached, v.drop)
				}
			})
		})
	}
}

// TestScrubStructTree_TooDeep pins that a tree nested past
// [document.MaxTreeDepth] is refused rather than read as holding no copy of the
// text a redaction removed.
func TestScrubStructTree_TooDeep(t *testing.T) {
	doc := deepDoc(t, nil, "<< /S /Div /K %d 0 R >>", "<< /S /P /Pg 3 0 R /K 7 >>")
	scrub := &structTextScrub{
		doc: doc, pageNum: 3, removed: map[int]bool{7: true},
		uses:    make(map[int]*contentSides),
		memo:    make(map[structWalkKey]contentSides),
		walking: make(map[int]bool),
	}
	atAnyDepth(t, func(ctx context.Context) {
		scrub.kids(ctx, ast.PdfIndirectRef{ObjectNum: 4}, 0, 0)
	})
	if !document.IsTreeTooDeep(scrub.err) {
		t.Errorf("error = %v, want the structure tree refused", scrub.err)
	}

	// The deepest tree read, from its first element down.
	scrub.err = nil
	clear(scrub.memo)
	atAnyDepth(t, func(ctx context.Context) {
		scrub.kids(ctx, ast.PdfIndirectRef{ObjectNum: 4 + deepNodes - document.MaxTreeDepth + 1}, 0, 0)
	})
	if use := scrub.uses[4+deepNodes-document.MaxTreeDepth+1]; scrub.err != nil || use == nil || !use.removed {
		t.Errorf("the removed content under %d levels was not found: %v", document.MaxTreeDepth, scrub.err)
	}
}

// TestPruneArticleBeads_AnyLength covers ISO 32000-1, 12.4.3, whose bead ring
// has no bound: a bead on a removed page leaves the ring however many beads
// come before it.
func TestPruneArticleBeads_AnyLength(t *testing.T) {
	atAnyDepth(t, func(ctx context.Context) {
		doc := deepDoc(t, nil, "<< /P 3 0 R /N %d 0 R >>",
			fmt.Sprintf("<< /P %d 0 R /N 4 0 R >>", deepNodes+5), "<< /Type /Page >>")
		ring, _ := (&beadRings{}).read(ctx, doc, ast.PdfIndirectRef{ObjectNum: 4})
		if len(ring) != deepNodes+1 {
			t.Errorf("the ring holds %d beads, want %d", len(ring), deepNodes+1)
		}
	})
}

// TestDocumentElement_LongRoleMap covers ISO 32000-1, 14.7.3, which follows a
// role map until it leads to a standard type, with no bound on its steps: only
// one that leads back to itself maps to nothing.
func TestDocumentElement_LongRoleMap(t *testing.T) {
	t.Parallel()

	doc, alloc := newMutationDoc(t, rawPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
	}))
	roles := ast.PdfDict{"Loop": ast.PdfName("Back"), "Back": ast.PdfName("Loop")}
	for i := range 1000 {
		roles[ast.PdfName(fmt.Sprintf("R%d", i))] = ast.PdfName(fmt.Sprintf("R%d", i+1))
	}
	roles["R1000"] = ast.PdfName("Document")
	root := ast.PdfDict{"RoleMap": roles}
	for role, want := range map[string]bool{"R0": true, "Loop": false} {
		if got := isDocumentElement(context.Background(), alloc, doc, root, ast.PdfDict{"S": ast.PdfName(role)}, make(map[structType]bool)); got != want {
			t.Errorf("isDocumentElement of an element mapped from %s = %v, want %v", role, got, want)
		}
	}
}
