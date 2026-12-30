package tagging

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestPageContentBytes_RefusesPastTheBound pins that the tagger refuses a page
// whose /Contents parts sum past [limits.MaxPageContentBytes] with
// [limits.ErrPageContentTooLarge]: two 20 KiB parts pass a quarter of a 64 KiB
// stream budget, and read whole under the default one. A part past the whole
// budget, 16 KiB, is not skipped as one the file damages.
func TestPageContentBytes_RefusesPastTheBound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	part := bytes.Repeat([]byte(" "), 20<<10)
	var packed bytes.Buffer
	zw := zlib.NewWriter(&packed)
	_, _ = zw.Write(part)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents [4 0 R 5 0 R] >>",
		fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", packed.Len(), packed.Bytes()),
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(part), part),
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs)+1)
	for i, o := range objs {
		offs[i+1] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&b, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	data := b.Bytes()

	for _, tc := range []struct {
		name string
		l    models.Limits
		want error
	}{
		{"default", models.Limits{}, nil},
		{"64 KiB", models.Limits{MaxStreamBytes: 64 << 10}, limits.ErrPageContentTooLarge},
		{"16 KiB", models.Limits{MaxStreamBytes: 16 << 10}, limits.ErrStreamTooLarge},
	} {
		doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil, document.WithLimits(tc.l))
		if err != nil {
			t.Fatalf("%s: NewDocument: %v", tc.name, err)
		}
		catalog, err := document.ResolveCatalog(ctx, doc)
		if err != nil {
			t.Fatalf("%s: ResolveCatalog: %v", tc.name, err)
		}
		pages, err := document.ResolvePages(ctx, doc, catalog)
		if err != nil || len(pages) != 1 {
			t.Fatalf("%s: ResolvePages = %d pages, %v", tc.name, len(pages), err)
		}
		content, err := pageContentBytes(ctx, nil, doc, pages[0])
		if !errors.Is(err, tc.want) || (tc.want == nil && len(content) < 2*len(part)) {
			t.Errorf("%s: pageContentBytes = %d bytes, %v; want %v", tc.name, len(content), err, tc.want)
		}
	}
}
