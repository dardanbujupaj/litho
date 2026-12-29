package content

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// checksContext is done from its (left+1)th check on, so a test can end a
// read at each of its checks in turn.
type checksContext struct {
	context.Context
	left int
}

func (c *checksContext) Err() error {
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

// everyCheck runs read under a context done at its first check, then its
// second, and so on until read ends without meeting the end of the context.
// read fails t itself where it gives an incomplete answer and no error.
func everyCheck(t *testing.T, read func(ctx context.Context) error) {
	t.Helper()
	for n := range 1000 {
		ctx := &checksContext{Context: context.Background(), left: n}
		if err := read(ctx); err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("done at check %d: error %v, want %v", n, err, context.Canceled)
		}
		if ctx.left > 0 {
			return
		}
	}
	t.Fatal("the read still checks its context after 1000 checks")
}

// TestCancelledInlineImageFailsTheParse pins that a parse whose context ends
// while it looks for the end of an inline image's data fails, rather than
// return the operations before the image as if the stream held no more.
func TestCancelledInlineImageFailsTheParse(t *testing.T) {
	t.Parallel()

	samples := strings.Repeat("x", 3*inlineImageCheckInterval)
	for name, src := range map[string]string{
		"BI":           "q BI /W 1 ID " + samples + " EI Q 1 g",
		"ID alone":     "q ID " + samples + " EI Q 1 g",
		"DCTDecode":    "q BI /F /DCT ID " + samples + "\xff\xd9 EI Q 1 g",
		"a second BI":  "q BI /W 1 ID x EI BI /W 1 ID " + samples + " EI Q 1 g",
		"no EI at all": "q BI /W 1 ID " + samples,
	} {
		for reading, opts := range map[string][]Option{
			"veraPDF": nil, "repair": {ForRepair()}, "whole": {WholeStream()}, "PDF.js": {SplitGluedOperators()},
		} {
			t.Run(name+"/"+reading, func(t *testing.T) {
				t.Parallel()
				want, err := ParseStreamData(context.Background(), []byte(src), opts...)
				if err != nil {
					t.Fatal(err)
				}
				everyCheck(t, func(ctx context.Context) error {
					got, err := ParseStreamData(ctx, []byte(src), opts...)
					if err == nil && len(got) != len(want) {
						t.Errorf("%d operations and no error, want %d", len(got), len(want))
					}
					return err
				})
			})
		}
	}
}

// TestCancelledDecodeFailsThePage pins that a context that ends while a
// content stream decodes fails the page, the last stream of it included,
// rather than leave the stream out as one that is damaged.
func TestCancelledDecodeFailsThePage(t *testing.T) {
	t.Parallel()

	file := []byte("%PDF-1.7\n1 0 obj\n<</Type /Catalog /Pages 2 0 R>>\nendobj\n" +
		"2 0 obj\n<</Type /Pages /Kids [] /Count 0>>\nendobj\ntrailer\n<</Size 3 /Root 1 0 R>>\n%%EOF\n")
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(file), int64(len(file)), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	w := zlib.NewWriter(&packed)
	if _, err := w.Write([]byte("q 1 g Q")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	node := ast.NewStream(ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}, packed.Bytes())
	everyCheck(t, func(ctx context.Context) error {
		ops, err := ParsePageContent(ctx, doc, node)
		if err == nil && len(ops) != 3 {
			t.Errorf("%d operations and no error, want 3", len(ops))
		}
		return err
	})
}
