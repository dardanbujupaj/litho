package mutations

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// sharedArrayPDF builds a tagged document of two pages, objects 3 and 4, whose
// n elements, objects 7 and up, sit on each in turn and lead to the array at
// object 6: as their /Ref, as their attributes, as the /Headers of those, or as
// the /ParentTree entry of one of the annotations page 1 lists.
func sharedArrayPDF(n int, shares string) []byte {
	var refs, nums, annots strings.Builder
	for i := range n {
		fmt.Fprintf(&refs, "%d 0 R ", 7+i)
		fmt.Fprintf(&nums, "%d 6 0 R ", i)
		fmt.Fprintf(&annots, "%d 0 R ", 7+n+i)
	}
	array, entry, root, page := refs.String(), "", "", ""
	switch shares {
	case "ref":
		entry, root = "/Ref 6 0 R", "/ParentTree << /Nums [0 6 0 R 1 6 0 R] >>"
	case "attributes":
		array, entry = strings.Repeat("<< /O /Table /Headers [(e1)] >> ", n), "/A 6 0 R"
	case "headers":
		array, entry = strings.Repeat("(e1) ", n), "/A << /O /Table /Headers 6 0 R >>"
	case "parent tree":
		root = "/ParentTree << /Nums [" + nums.String() + "] >>"
		page = "/Annots [" + annots.String() + "]"
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] " + page + " >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /Type /StructTreeRoot /K [" + refs.String() + "] " + root + " >>",
		"[" + array + "]",
	}
	for i := range n {
		objs = append(objs, fmt.Sprintf("<< /Type /StructElem /S /P /P 5 0 R /Pg %d 0 R /K 0 /ID (e%d) %s >>", 3+i%2, i, entry))
	}
	for i := range n {
		objs = append(objs, fmt.Sprintf("<< /Type /Annot /Subtype /Text /Rect [0 0 9 9] /StructParent %d >>", i))
	}
	return rawPDF(objs)
}

// TestSharedArrays_ReadOnce pins that an array written as an object of its own
// is read once for all the elements, or keys, that name it: a file of a few
// megabytes holds tens of thousands of both, and their product takes minutes,
// or gigabytes of output.
func TestSharedArrays_ReadOnce(t *testing.T) {
	const n = 40_000
	ops := map[string]func(ctx context.Context, data []byte, out io.Writer) error{
		"delete": func(ctx context.Context, data []byte, _ io.Writer) error {
			doc, alloc := newMutationDoc(t, data)
			pages, err := documentPages(ctx, doc)
			if err != nil {
				return err
			}
			return DeletePages(ctx, alloc, doc, pages, []int{1})
		},
		"split": func(ctx context.Context, data []byte, out io.Writer) error {
			doc, _ := newMutationDoc(t, data)
			pages, err := documentPages(ctx, doc)
			if err != nil {
				return err
			}
			return Split(ctx, doc, NewSplitSource(doc, pages), []int{1}, out, "", false, CompactOptions{}, DefaultSplitBookmarkConfig(), nil, nil)
		},
		"merge": func(ctx context.Context, data []byte, out io.Writer) error {
			var sources []MergeSource
			for range 2 {
				doc, _ := newMutationDoc(t, data)
				pages, err := documentPages(ctx, doc)
				if err != nil {
					return err
				}
				sources = append(sources, MergeSource{Doc: doc, Pages: pages})
			}
			return Merge(ctx, sources, out, "", false, CompactOptions{}, DefaultMergeBookmarkConfig(), nil, nil)
		},
	}
	for _, tt := range []struct{ shares, op string }{
		{"ref", "delete"}, {"ref", "merge"},
		{"parent tree", "delete"}, {"parent tree", "split"}, {"parent tree", "merge"},
		{"attributes", "merge"}, {"headers", "merge"},
	} {
		t.Run(tt.shares+", "+tt.op, func(t *testing.T) {
			data := sharedArrayPDF(n, tt.shares)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			var out bytes.Buffer
			if err := ops[tt.op](ctx, data, &out); err != nil {
				t.Fatal(err)
			}
			if ctx.Err() != nil {
				t.Error("the walk did not end in time")
			}
			if out.Len() > 4*len(data) {
				t.Errorf("%d bytes written from %d", out.Len(), len(data))
			}
		})
	}
}

// TestSharedArrays_PrunedInPlace pins what the elements and the keys that share
// an array hold once a page is deleted: the array without what described the
// page, or nothing when all of it did.
func TestSharedArrays_PrunedInPlace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	refs := func(nums ...int) string {
		var out ast.PdfArray
		for _, n := range nums {
			out = append(out, ast.PdfIndirectRef{ObjectNum: n})
		}
		return fmt.Sprint(out)
	}
	prune := func(array string) (func(int) ast.PdfDict, func(int) string) {
		data := bytes.Replace(sharedArrayPDF(4, "ref"), []byte("[7 0 R 8 0 R 9 0 R 10 0 R ]\nendobj\n7"), []byte(array+"\nendobj\n7"), 1)
		doc, alloc := newMutationDoc(t, data)
		pages, err := documentPages(ctx, doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := DeletePages(ctx, alloc, doc, pages, []int{1}); err != nil {
			t.Fatal(err)
		}
		dict := func(num int) ast.PdfDict {
			d, _ := resolveDictAllocFirst(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: num})
			return d
		}
		return dict, func(num int) string {
			a, _ := resolveArrayAllocFirst(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: num})
			return fmt.Sprint(a)
		}
	}

	dict, array := prune("[7 0 R 8 0 R 9 0 R 10 0 R ]")
	if got, want := array(6), refs(8, 10); got != want {
		t.Errorf("the array holds %s, want %s", got, want)
	}
	for _, num := range []int{8, 10} {
		if got := dict(num)["Ref"]; got != (ast.PdfIndirectRef{ObjectNum: 6}) {
			t.Errorf("element %d: /Ref %v, want the array", num, got)
		}
	}
	tree, _ := dict(5)["ParentTree"].(ast.PdfDict)
	if nums, _ := tree["Nums"].(ast.PdfArray); len(nums) != 4 {
		t.Errorf("/Nums %v, want both keys", nums)
	}

	dict, _ = prune("[7 0 R 9 0 R ]              ")
	for _, num := range []int{8, 10} {
		if got, has := dict(num)["Ref"]; has {
			t.Errorf("element %d: /Ref %v, want none", num, got)
		}
	}
	if tree, has := dict(5)["ParentTree"].(ast.PdfDict); has && len(tree["Nums"].(ast.PdfArray)) > 0 {
		t.Errorf("/ParentTree %v, want no key", tree)
	}
}

// TestSharedArrays_RenamedOnce pins that the identifiers of attributes several
// elements share are renamed once: renamed again, one takes the name another
// identifier was given.
func TestSharedArrays_RenamedOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	doc, alloc := newMutationDoc(t, sharedArrayPDF(1, ""))
	out := emptyStructOutput(alloc, "")
	out.target = doc
	s := &structSource{idRenames: map[string]string{"a": "b", "b": "c"}}
	headers := alloc.Alloc(ast.PdfArray{ast.PdfString("a")})
	attr := ast.PdfDict{"Headers": ast.PdfArray{ast.PdfString("a")}}
	shared := alloc.Alloc(ast.PdfArray{attr, ast.PdfDict{"Headers": headers}, ast.PdfDict{"Headers": headers}})
	done := make(map[int]bool)
	for range 2 {
		out.renameHeaders(ctx, s, shared, done)
	}
	want := fmt.Sprint(ast.PdfArray{ast.PdfString("b")})
	if got := fmt.Sprint(attr["Headers"]); got != want {
		t.Errorf("direct /Headers %s, want %s", got, want)
	}
	if got := fmt.Sprint(alloc.Pending()[headers.ObjectNum]); got != want {
		t.Errorf("shared /Headers %s, want %s", got, want)
	}
}

// documentPages returns the pages of doc.
func documentPages(ctx context.Context, doc *document.Document) ([]*document.Page, error) {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, err
	}
	return document.ResolvePages(ctx, doc, catalog)
}
