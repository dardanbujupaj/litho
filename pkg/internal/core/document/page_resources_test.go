package document

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// openResourcePages opens a document of the objects objs, numbered from 1, the
// first its catalog, and returns its pages.
func openResourcePages(t *testing.T, objs ...string) (*Document, []*Page) {
	t.Helper()
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for i, obj := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n\r\n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, start)

	ctx := context.Background()
	doc, err := NewDocument(ctx, strings.NewReader(b.String()), int64(b.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := ResolvePages(ctx, doc, catalog)
	if err != nil {
		t.Fatal(err)
	}
	return doc, pages
}

// TestMergedResources pins what the merge gives a category three nodes state:
// the page's entry where it states one, else the nearest ancestor's, and
// nothing from above a node whose category is no dictionary. It leaves the
// dictionaries of the document as they are.
func TestMergedResources(t *testing.T) {
	t.Parallel()
	doc, pages := openResourcePages(t,
		"<< /Type /Catalog /Pages 2 0 R >>",
		`<< /Type /Pages /Kids [3 0 R 6 0 R] /Count 3 /MediaBox [0 0 9 9] /Resources <<
			/Font << /A /Root /B /Root /C /Root >> /XObject 7 0 R /ColorSpace << /S /Root >> /Pattern << /P /Root >> >> >>`,
		`<< /Type /Pages /Parent 2 0 R /Kids [4 0 R 5 0 R] /Count 2 /Resources <<
			/Font << /B /Node /C /Node >> /XObject 7 0 R /ColorSpace /None >> >>`,
		`<< /Type /Page /Parent 3 0 R /Resources <<
			/Font << /C /Page >> /XObject << /Y /Page >> /ColorSpace << /T /Page >> /Shading << /H /Page >> >> >>`,
		"<< /Type /Page /Parent 3 0 R >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font 7 >> >>",
		"<< /X /Shared /Y /Shared >>",
	)
	want := []map[ast.PdfName]ast.PdfObject{
		{
			"Font":       ast.PdfDict{"A": ast.PdfName("Root"), "B": ast.PdfName("Node"), "C": ast.PdfName("Page")},
			"XObject":    ast.PdfDict{"X": ast.PdfName("Shared"), "Y": ast.PdfName("Page")},
			"ColorSpace": ast.PdfDict{"T": ast.PdfName("Page")},
			"Pattern":    ast.PdfDict{"P": ast.PdfName("Root")},
			"Shading":    ast.PdfDict{"H": ast.PdfName("Page")},
		},
		{
			"Font":       ast.PdfDict{"A": ast.PdfName("Root"), "B": ast.PdfName("Node"), "C": ast.PdfName("Node")},
			"XObject":    ast.PdfDict{"X": ast.PdfName("Shared"), "Y": ast.PdfName("Shared")},
			"ColorSpace": ast.PdfName("None"),
			"Pattern":    ast.PdfDict{"P": ast.PdfName("Root")},
		},
		{
			"Font":       ast.PdfInt(7),
			"XObject":    ast.PdfDict{"X": ast.PdfName("Shared"), "Y": ast.PdfName("Shared")},
			"ColorSpace": ast.PdfDict{"S": ast.PdfName("Root")},
			"Pattern":    ast.PdfDict{"P": ast.PdfName("Root")},
		},
	}
	ctx := context.Background()
	for range 2 { // the second time from what the first merged
		for i, page := range pages {
			got := make(map[ast.PdfName]ast.PdfObject)
			for key, value := range page.MergedResources(ctx, doc) {
				resolved, err := ResolveObject(ctx, doc, value)
				if err != nil {
					t.Fatal(err)
				}
				got[key] = resolved
			}
			if !reflect.DeepEqual(got, want[i]) {
				t.Errorf("page %d merges to %v, want %v", i+1, got, want[i])
			}
		}
	}
}

// TestMergedResources_PagesShareInherited pins what a page tree costs whose
// root names many resources and whose pages each state one of their own:
// reading the tree holds the root's entries once, not once a page.
func TestMergedResources_PagesShareInherited(t *testing.T) { //nolint:paralleltest // it counts the bytes the process allocates
	const n = 600
	var fonts, kids bytes.Buffer
	for i := range n {
		fmt.Fprintf(&fonts, "/F%d 3 0 R ", i)
		fmt.Fprintf(&kids, "%d 0 R ", 4+i)
	}
	objs := slices.Concat([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] /MediaBox [0 0 9 9] /Resources << /Font << %s >> >> >>", n, &kids, &fonts),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}, slices.Repeat([]string{"<< /Type /Page /Parent 2 0 R /Resources << /Font << /X 3 0 R >> >> >>"}, n))

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	doc, pages := openResourcePages(t, objs...)
	runtime.ReadMemStats(&after)
	// Merged at every page, the fonts alone take 40 bytes for each of n × n.
	if got, most := after.TotalAlloc-before.TotalAlloc, uint64(8<<20); got > most {
		t.Errorf("reading %d pages under %d fonts allocates %d bytes, want at most %d", n, n, got, most)
	}

	fontsOf := func(p *Page) int {
		fonts, err := ResolveDict(context.Background(), doc, p.MergedResources(context.Background(), doc)["Font"])
		if err != nil {
			t.Fatal(err)
		}
		return len(fonts)
	}
	if got := fontsOf(pages[n-1]); got != n+1 {
		t.Errorf("the last page names %d fonts, want %d", got, n+1)
	}
}
