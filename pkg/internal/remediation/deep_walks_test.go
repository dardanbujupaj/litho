package remediation

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// deepLevels is how many objects a deep tree of these tests chains, far past
// any depth a recursive walk could reach. The race detector makes each cost
// several times more, so its runs chain fewer.
func deepLevels() int {
	if raceEnabled {
		return 3000
	}
	return 100_000
}

// deepTree is a document whose tree is one long chain.
type deepTree struct {
	catalog, page string
	// head is object 4, naming object 5, the top of the chain.
	head string
	// node is a link of the chain, kids standing for the next one and parent
	// for the one above it.
	node string
	// last holds the objects at the end of the chain, bottom and next standing
	// for the first two.
	last []string
}

// build returns the document with levels links, each naming the next one
// twice when doubled is set, and the object number of the end of the chain.
func (d deepTree) build(levels int, doubled bool) ([]byte, int) {
	bottom := 5 + levels
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R " + d.catalog + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] " + d.page + " >>",
		d.head,
	}
	for num := 5; num < bottom; num++ {
		next := fmt.Sprintf("%d 0 R", num+1)
		kids := next
		if doubled {
			kids = next + " " + next
		}
		objs = append(objs, strings.NewReplacer("kids", kids, "next", next, "parent", fmt.Sprintf("%d 0 R", num-1)).Replace(d.node))
	}
	r := strings.NewReplacer("bottom", fmt.Sprintf("%d 0 R", bottom), "next", fmt.Sprintf("%d 0 R", bottom+1), "parent", fmt.Sprintf("%d 0 R", bottom-1))
	for _, obj := range d.last {
		objs = append(objs, r.Replace(obj))
	}
	return buildStructPDF(objs...), bottom
}

// withStack runs walk with goroutine stacks held to 64 MB, past which the
// runtime ends the process, and fails the test when walk is not done in twenty
// seconds ([testlimit.Duration]): a walk of a chain costs its length.
func withStack(t *testing.T, walk func(ctx context.Context)) {
	t.Helper()
	defer debug.SetMaxStack(debug.SetMaxStack(64 << 20))
	ctx, cancel := context.WithTimeout(context.Background(), testlimit.Duration(20*time.Second))
	defer cancel()
	walk(ctx)
	if ctx.Err() != nil {
		t.Fatal("the walk did not end before the deadline")
	}
}

// headAt stands for the head of the chain in [TestFixersReachTheEndOfDeepTrees].
const headAt = -1 << 30

const (
	deepStructCatalog = "/StructTreeRoot 4 0 R /MarkInfo << /Marked true >>"
	deepStructHead    = "<< /Type /StructTreeRoot /K 5 0 R /ParentTree << /Nums [] >> >>"
	deepStructNode    = "<< /Type /StructElem /S /Sect /P parent /K [kids] >>"
	jsAction          = "<< /S /JavaScript /JS (x) >>"
	namedAction       = "/S /Named /N /NextPage"
)

// pendingText returns the object num as the fixer left it, "" when it did not
// write it.
func pendingText(alloc *writer.ObjAllocator, num int) string {
	obj, ok := alloc.Pending()[num]
	if !ok {
		return ""
	}
	return obj.String()
}

// TestFixersReachTheEndOfDeepTrees pins that a fixer repairs what the end of a
// tree holds, however many objects lie above it, whether each names the next
// one once or twice. A fixer that stopped short would leave a violation there
// while its report says it repaired the rest.
func TestFixersReachTheEndOfDeepTrees(t *testing.T) {
	t.Parallel()
	type fixer func(context.Context, *writer.ObjAllocator, *document.Document, Options, []compliance.Violation, string) ([]string, error)
	structTree := func(last string) deepTree {
		return deepTree{catalog: deepStructCatalog, head: deepStructHead, node: deepStructNode, last: []string{last}}
	}
	fields := func(last string) deepTree {
		return deepTree{catalog: "/AcroForm << /Fields [4 0 R] >>", head: "<< /T (a) /TU (a) /Kids [5 0 R] >>", node: "<< /T (a) /TU (a) /Parent parent /Kids [kids] >>", last: []string{last}}
	}
	outline := func(last string) deepTree {
		return deepTree{catalog: "/Outlines 4 0 R " + "/StructTreeRoot << /Type /StructTreeRoot /K next >>", head: "<< /First 5 0 R >>", node: "<< /Title (a) /First next /Next next >>",
			last: []string{last, "<< /Type /StructElem /S /P /Pg 3 0 R /K 0 >>"}}
	}
	form := func(body, res string) string {
		return fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << %s >> /Length %d >>\nstream\n%s\nendstream", res, len(body), body)
	}
	tests := []struct {
		name    string
		tree    deepTree
		fix     fixer
		profile string
		// at is how far from the end of the chain the object written is, or
		// headAt for the head of it, and
		// has and lacks what its text must and must not hold.
		at         int
		has, lacks string
	}{
		{"figure-alt", structTree("<< /Type /StructElem /S /Figure /P parent >>"), fixFigureAlt, "PDF/UA-1", 0, "/Alt", ""},
		{"empty-figure", structTree("<< /Type /StructElem /S /Figure /P parent >>"), fixEmptyFigure, "PDF/UA-1", -1, "/Sect", "bottom"},
		{"note-id", structTree("<< /Type /StructElem /S /Note /P parent >>"), fixNoteID, "PDF/UA-1", 0, "/ID", ""},
		{"struct-parent", structTree("<< /Type /StructElem /S /P >>"), fixStructParent, "PDF/UA-1", 0, "/P parent", ""},
		{"heading-level", deepTree{catalog: deepStructCatalog, head: deepStructHead, node: strings.ReplaceAll(deepStructNode, "/Sect", "/Document"), last: []string{"<< /Type /StructElem /S /H /P parent >>"}}, fixHeadingLevel, "PDF/UA-2", 0, "/H1", ""},
		{"lang", structTree("<< /Type /StructElem /S /P /P parent /Lang (not a tag!) >>"), fixCatalogLang, "PDF/UA-1", 0, "/S", "/Lang"},
		{"action chain", deepTree{catalog: "/OpenAction 4 0 R", head: "<< " + namedAction + " /Next 5 0 R >>", node: "<< " + namedAction + " /Next [kids] >>", last: []string{jsAction}}, fixJavaScript, "PDF/A-2b", -1, "/Named", "/Next "},
		{"cut action chain", deepTree{catalog: "/OpenAction 4 0 R", head: "<< " + namedAction + " /Next 5 0 R >>", node: "<< /S /JavaScript /JS (x) /Next [kids] >>", last: []string{"<< " + namedAction + " >>"}}, fixJavaScript, "PDF/A-2b", headAt, "bottom", ""},
		{"outline action", outline("<< /Title (b) /A " + jsAction + " >>"), fixJavaScript, "PDF/A-2b", 0, "/Title", "/A "},
		{"field action", fields("<< /T (z) /FT /Tx /AA << /K " + jsAction + " >> >>"), fixJavaScript, "PDF/A-2b", 0, "/T", "/AA"},
		{"field tooltip", fields("<< /T (z) /FT /Tx >>"), fixFormTooltip, "PDF/UA-1", 0, "/TU", ""},
		{"signature field", fields("<< /T (z) /FT /Sig /V << /Type /Sig >> >>"), fixSignatureStrip, "PDF/A-2b", 0, "/T", "/V"},
		{"outline destination", outline("<< /Title (b) /A << /S /GoTo /D [3 0 R /Fit] >> >>"), fixStructDest, "PDF/UA-2", 0, "/SD", ""},
		{"chained destination", deepTree{catalog: "/OpenAction 4 0 R /StructTreeRoot << /Type /StructTreeRoot /K next >>", head: "<< " + namedAction + " /Next 5 0 R >>", node: "<< " + namedAction + " /Next [kids] >>", last: []string{"<< /S /GoTo /D [3 0 R /Fit] >>", "<< /Type /StructElem /S /P /Pg 3 0 R /K 0 >>"}}, fixStructDest, "PDF/UA-2", 0, "/SD", ""},
		{"graphics state", deepTree{page: "/Resources << /XObject << /A 4 0 R >> >>", head: form("/A Do", "/XObject << /A 5 0 R >>"), node: form("/A Do", "/XObject << /A next /B next >>"), last: []string{form("/G gs", "/ExtGState << /G << /CA 0.5 >> >>")}}, fixTransparency, "PDF/A-1b", 0, "/ExtGState", "/CA 0.5"},
	}
	for _, tt := range tests {
		for _, doubled := range []bool{false, true} {
			name, levels := tt.name, deepLevels()
			if doubled {
				// Read once per path, 2^levels.
				name, levels = tt.name+", doubled", 300
			}
			t.Run(name, func(t *testing.T) {
				tree := tt.tree
				bottomRef := fmt.Sprintf("%d 0 R", 5+levels)
				tree.catalog = strings.ReplaceAll(tree.catalog, "next", fmt.Sprintf("%d 0 R", 6+levels))
				data, bottom := tree.build(levels, doubled)
				doc, alloc := newTestDoc(t, data)
				withStack(t, func(ctx context.Context) {
					if _, err := tt.fix(ctx, alloc, doc, Options{}, nil, tt.profile); err != nil {
						t.Errorf("fix: %v", err)
					}
				})
				num := bottom + tt.at
				if tt.at == headAt {
					num = 4
				}
				got := pendingText(alloc, num)
				parent := fmt.Sprintf("%d 0 R", bottom-1)
				r := strings.NewReplacer("bottom", bottomRef, "parent", parent)
				if has := r.Replace(tt.has); !strings.Contains(got, has) {
					t.Errorf("object %d = %q, want %q in it", num, got, has)
				}
				if lacks := r.Replace(tt.lacks); lacks != "" && strings.Contains(got, lacks) {
					t.Errorf("object %d = %q, want no %q in it", num, got, lacks)
				}
			})
		}
	}
}

// TestLookupsReachTheEndOfDeepTrees is [TestFixersReachTheEndOfDeepTrees] for
// the walks that answer a question a fixer asks.
func TestLookupsReachTheEndOfDeepTrees(t *testing.T) {
	t.Parallel()
	form := func(body, rest string) string {
		return fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 9 9] %s /Length %d >>\nstream\n%s\nendstream", rest, len(body), body)
	}
	const names = "/Resources << /XObject << /A next /B next >> >>"
	tests := []struct {
		name string
		tree deepTree
		ask  func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, bottom int) bool
	}{
		{
			"tagged content of a form",
			deepTree{head: "null", node: form("/A Do /B Do", names), last: []string{form("/P BMC EMC", "")}},
			func(ctx context.Context, _ *writer.ObjAllocator, doc *document.Document, _ int) bool {
				res := ast.PdfDict{"XObject": ast.PdfDict{"A": ast.PdfIndirectRef{ObjectNum: 5}}}
				return formMarksContent(ctx, doc, res, content.Operation{Operator: "Do", Operands: []ast.PdfObject{ast.PdfName("A")}})
			},
		},
		{
			"blending profile of a form",
			deepTree{head: "null", node: form("", names), last: []string{
				form("", "/Group << /S /Transparency /CS [/ICCBased next] >>"),
				"<< /N 3 /Length 3 >>\nstream\nabc\nendstream",
			}},
			func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, _ int) bool {
				return formsBlendIn(ctx, alloc, doc, []byte("abc"), make(map[int]bool), blendSource{obj: ast.PdfIndirectRef{ObjectNum: 5}})
			},
		},
		{
			"file specification of a name tree",
			deepTree{head: "null", node: "<< /Kids [kids] >>", last: []string{"<< /Names [(k) next] >>", "<< /Type /Filespec >>"}},
			func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, bottom int) bool {
				specs := make(map[int]bool)
				fixAFInEmbeddedFilesTree(ctx, doc, alloc, ast.PdfDict{"Names": ast.PdfDict{"EmbeddedFiles": ast.PdfIndirectRef{ObjectNum: 5}}}, specs)
				return len(specs) == 1 && specs[bottom+1]
			},
		},
		{
			"content streams of a page",
			deepTree{head: "null", node: "[kids]", last: []string{"<< /Length 0 >>\nstream\n\nendstream"}},
			func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, bottom int) bool {
				out := make(map[int]bool)
				pageContentParts(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 5}, out)
				return len(out) == 1 && out[bottom]
			},
		},
		{
			"element of a content item",
			deepTree{catalog: deepStructCatalog, head: deepStructHead, node: deepStructNode, last: []string{"<< /Type /StructElem /S /P /P parent /Pg 3 0 R /K 0 >>"}},
			func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, bottom int) bool {
				tree := readUntaggedTree(ctx, alloc, doc)
				tree.container = ast.PdfIndirectRef{ObjectNum: 4}
				own := tree.ownerOf(ctx, 3, 0)
				spot := tree.kidOf(ctx, ast.PdfIndirectRef{ObjectNum: bottom})
				return own.elem.ObjectNum == bottom && own.kid.ObjectNum == 5 && own.sub.ObjectNum == 6 &&
					spot.kid.ObjectNum == 5 && spot.sub.ObjectNum == 6
			},
		},
		{
			"widget left out of the form",
			deepTree{catalog: "/AcroForm 4 0 R", head: "<< /Fields [5 0 R] >>", node: "<< /T (a) /Parent parent /Kids [kids] >>", last: []string{"<< /Subtype /Widget /Parent parent >>"}},
			func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, bottom int) bool {
				pruneRemovedWidgets(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 1}, map[int]bool{bottom: true})
				acroForm := resolveFromAllocOrDoc(ctx, alloc, doc, resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 1})["AcroForm"].(ast.PdfIndirectRef))
				fields, _ := acroForm["Fields"].(ast.PdfArray)
				return fields != nil && len(fields) == 0
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, bottom := tt.tree.build(deepLevels(), true)
			doc, alloc := newTestDoc(t, data)
			withStack(t, func(ctx context.Context) {
				if !tt.ask(ctx, alloc, doc, bottom) {
					t.Error("the end of the tree was not read")
				}
			})
		})
	}
}

// TestDirectNestingIsReadWhole pins that the walks of one object's direct
// values go as deep as the object nests: past a depth they stopped at, a value
// kept what the rest of the document no longer holds.
func TestDirectNestingIsReadWhole(t *testing.T) {
	t.Parallel()
	const levels = 9000
	nest := func(obj ast.PdfObject) ast.PdfObject {
		for range levels {
			obj = ast.PdfArray{obj}
		}
		return obj
	}
	inner := func(obj ast.PdfObject) ast.PdfObject {
		for range levels {
			arr, _ := obj.(ast.PdfArray)
			if len(arr) != 1 {
				t.Fatalf("a level holds %v, want one value", obj)
			}
			obj = arr[0]
		}
		return obj
	}
	doc, alloc := newTestDoc(t, buildStructPDF("<< /Type /Catalog >>"))
	withStack(t, func(ctx context.Context) {
		found := make(map[int]ast.PdfIndirectRef)
		findICCBasedProfiles(nest(ast.PdfArray{ast.PdfName("ICCBased"), ast.PdfIndirectRef{ObjectNum: 7}}), found)
		if len(found) != 1 {
			t.Error("the ICCBased space was not found")
		}

		dest := ast.PdfArray{ast.PdfIndirectRef{ObjectNum: 3}, ast.PdfName("XYZ"), ast.PdfInt(1), ast.PdfInt(2), ast.PdfNull{}}
		scaled, changed := scaleDests(nest(dest), map[int]float64{3: 2})
		if !changed || inner(scaled).String() == dest.String() {
			t.Error("the destination was not scaled")
		}

		spec := ast.PdfDict{"Type": ast.PdfName("Filespec"), "F": ast.PdfString("a")}
		rewritten, changed := rewriteInlineValue(ctx, doc, nest(spec), 1, nil, func(int, *treewalk.Path, ast.PdfDict) (ast.PdfObject, bool) {
			return ast.PdfNull{}, true
		})
		if !changed || inner(rewritten) != (ast.PdfNull{}) {
			t.Error("the file specification was not rewritten")
		}

		view := ast.PdfDict{"S": ast.PdfName("Figure"), "Type": ast.PdfName("StructElem")}
		root := ast.PdfDict{"Type": ast.PdfName("StructTreeRoot"), "K": nest(view)}
		alloc.AllocAt(4, root)
		alloc.AllocAt(1, ast.PdfDict{"Type": ast.PdfName("Catalog"), "StructTreeRoot": ast.PdfIndirectRef{ObjectNum: 4}})
		if _, err := fixFigureAlt(ctx, alloc, doc, Options{}, nil, "PDF/UA-1"); err != nil {
			t.Fatal(err)
		}
		fig, _ := inner(pendingDict(t, alloc, 4)["K"]).(ast.PdfDict)
		if fig["Alt"] == nil {
			t.Error("the Figure was given no text")
		}
	})
}

// TestDirectFiguresAreJudgedOnce pins that Figures written directly in one
// another cost their number to take out, though the innermost names what keeps
// them all: each judged down to it anew costs the square.
func TestDirectFiguresAreJudgedOnce(t *testing.T) {
	t.Parallel()
	const levels, elements = 4000, 40
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /MarkInfo << /Marked true >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
	}
	sect := "<< /Type /StructElem /S /Sect /P 4 0 R /K [" +
		strings.Repeat("<< /S /Figure /K [", levels) + "1 0 R" + strings.Repeat("] >>", levels) + "] >>"
	kids := ""
	for i := range elements {
		kids += fmt.Sprintf("%d 0 R ", 5+i)
	}
	objs = append(objs, "<< /Type /StructTreeRoot /K ["+kids+"] /ParentTree << /Nums [] >> >>")
	objs = append(objs, slices.Repeat([]string{sect}, elements)...)
	doc, alloc := newTestDoc(t, buildStructPDF(objs...))
	withStack(t, func(ctx context.Context) {
		fixes, err := fixEmptyFigure(ctx, alloc, doc, Options{}, nil, "PDF/UA-1")
		if err != nil || len(fixes) > 0 {
			t.Errorf("took out %v, %v; want every Figure kept", fixes, err)
		}
	})
}

// TestFieldEntriesPastTheLevelsRead pins that a widget whose field entries lie
// past the levels a climb of the form reads is not taken for a field stating
// none: it keeps its value in view, its signature and /NeedAppearances. The
// same entries within those levels are read.
func TestFieldEntriesPastTheLevelsRead(t *testing.T) {
	t.Parallel()
	widget := func(levels int, entries string) (*document.Document, ast.PdfDict) {
		objs := []string{"<< /Type /Catalog >>", "<< /T (root) " + entries + " >>"}
		for num := 3; num < 2+levels; num++ {
			objs = append(objs, fmt.Sprintf("<< /T (f) /Parent %d 0 R >>", num-1))
		}
		objs = append(objs, fmt.Sprintf("<< /Subtype /Widget /Parent %d 0 R >>", len(objs)))
		doc, alloc := newTestDoc(t, buildStructPDF(objs...))
		return doc, resolveFromAllocOrDoc(context.Background(), alloc, doc, ast.PdfIndirectRef{ObjectNum: len(objs)})
	}
	const value, noValue, signed, unsigned = "/FT /Tx /V (a)", "/FT /Tx", "/FT /Sig /V << /Type /Sig >>", "/FT /Sig"
	for _, tt := range []struct {
		levels                   int
		entries                  string
		renders, signed, current bool
	}{
		{50, value, true, false, false},
		{50, noValue, false, false, true},
		{50, signed, false, true, true},
		{50, unsigned, false, false, true},
		{fieldname.MaxTreeDepth, noValue, false, false, true},
		{fieldname.MaxTreeDepth + 1, noValue, true, true, false},
		{fieldname.MaxTreeDepth + 1, signed, true, true, false},
	} {
		doc, annot := widget(tt.levels, tt.entries)
		ctx := context.Background()
		if got := rendersOwnValue(ctx, doc, annot, "Widget"); got != tt.renders {
			t.Errorf("%s %d levels up: rendersOwnValue = %v, want %v", tt.entries, tt.levels, got, tt.renders)
		}
		if got := signedSignatureWidget(ctx, doc, annot, "Widget"); got != tt.signed {
			t.Errorf("%s %d levels up: signedSignatureWidget = %v, want %v", tt.entries, tt.levels, got, tt.signed)
		}
		if got := appearanceShowsValue(ctx, doc, annot); got != tt.current {
			t.Errorf("%s %d levels up: appearanceShowsValue = %v, want %v", tt.entries, tt.levels, got, tt.current)
		}
	}
}

// TestStripActions_PastTheSpliceBudget pins that actions sharing more
// successors than [maxActionSpliceSteps] fail the run: half of them cut, the
// report would name a repair the document did not get.
func TestStripActions_PastTheSpliceBudget(t *testing.T) {
	t.Parallel()
	doc, alloc := newTestDoc(t, buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R /OpenAction 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"<< /S /JavaScript /JS (x) /Next << /S /JavaScript /JS (y) >> >>",
	))
	s := newActionSplice(alloc, doc, "PDF/A-2b")
	s.steps = maxActionSpliceSteps
	if _, err := stripActions(context.Background(), alloc, doc, s, true); !errors.Is(err, errActionSpliceTooLarge) {
		t.Errorf("stripActions = %v, want errActionSpliceTooLarge", err)
	}
}
