package colorusage

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// formDoc returns a document of one page that draws the form XObject 5, whose
// content is form, and the page.
func formDoc(t *testing.T, form string) (*document.Document, *document.Page) {
	t.Helper()

	const page = "q /Fm Do Q"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /Fm 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(page), page),
		fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 200 200] /Length %d >>\nstream\n%s\nendstream", len(form), form),
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offsets := make([]int, 0, len(objs))
	for i, obj := range objs {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offset)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)

	ctx := context.Background()
	doc, err := document.NewDocument(ctx, bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil || len(pages) != 1 {
		t.Fatalf("ResolvePages: %v (%d pages)", err, len(pages))
	}
	return doc, pages[0]
}

// TestPage_ReadsAFormOnceForTheDocument checks that a listing keeps the
// operations of the form it walks in the document's form cache, and that the
// next one takes them from there: the second document's form is empty, so a
// listing that parses it again finds no colour.
func TestPage_ReadsAFormOnceForTheDocument(t *testing.T) {
	t.Parallel()

	doc, page := formDoc(t, "1 0 0 rg 0 0 1 0 K 0 0 10 10 re B")
	want, err := Page(t.Context(), doc, page)
	if err != nil {
		t.Fatalf("Page: %v", err)
	}
	if len(want) != 2 {
		t.Fatalf("Page lists %d uses, want the form's two", len(want))
	}
	ops, ok := doc.CachedFormContent(5, document.FormVariantColors)
	if !ok {
		t.Fatal("the listing left no reading of the form in the document's form cache")
	}

	empty, emptyPage := formDoc(t, "")
	empty.SetCachedFormContent(5, document.FormVariantColors, ops, 1)
	got, err := Page(t.Context(), empty, emptyPage)
	if err != nil {
		t.Fatalf("Page: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Page with the form cached = %+v, want %+v", got, want)
	}
}
