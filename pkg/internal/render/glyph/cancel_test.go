package glyph

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// fileOf returns a document of objs, the bodies of objects 1 and up.
func fileOf(t *testing.T, objs []string, opts ...document.Option) *document.Document {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for i, obj := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n\r\n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(b.Bytes()), int64(b.Len()), nil, opts...)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// TestCacheForgetsACancelledLoad cancels a load while the substitute is read.
// The program then reads without its cmap, with no error, and a cache that
// kept that font would draw it at every later request.
func TestCacheForgetsACancelledLoad(t *testing.T) {
	t.Parallel()
	doc := fileOf(t, []string{"<< /Type /Font /Subtype /TrueType /BaseFont /Melior /Encoding /WinAnsiEncoding /FirstChar 65 /LastChar 65 /Widths [600] >>"})
	program := fontbuild.TrueType{PostScriptName: "Sub", Family: "Sub", Subfamily: "Regular", Glyphs: glyphs}.Build()
	ctx, cancel := context.WithCancel(context.Background())
	provider := func(context.Context, models.FontRequest) ([]Candidate, error) {
		return []Candidate{func(context.Context) ([]byte, error) {
			cancel()
			return program, nil
		}}, nil
	}
	cache := NewCache(doc, Options{Substitutes: provider})
	ref := ast.PdfIndirectRef{ObjectNum: 1}
	first, err := cache.Font(ctx, ref)
	if err != nil {
		t.Fatalf("first load: %v", err)
	}
	second, err := cache.Font(context.Background(), ref)
	if err != nil {
		t.Fatalf("second load: %v", err)
	}
	if first == second {
		t.Fatal("the cache kept the font of a cancelled load")
	}
	if second.prog.sfnt().unicode == nil {
		t.Error("the second load has no cmap")
	}
}

// doneAfter is done once its Err was asked checks times.
type doneAfter struct {
	context.Context
	checks int
}

func (c *doneAfter) Err() error {
	c.checks--
	if c.checks < 0 {
		return context.Canceled
	}
	return nil
}

// TestGlyphCancelledWhileDrawing keeps a drawing that ctx stopped apart from a
// glyph the program cannot draw.
func TestGlyphCancelledWhileDrawing(t *testing.T) {
	t.Parallel()
	program := fontbuild.CFF{FontName: "T", Glyphs: glyphs}.Build()
	f := load(t, simpleFont("Type1", descriptor(32, "FontFile3", program, ast.PdfDict{}), ast.PdfName("WinAnsiEncoding"), 500), Options{})
	g, err := f.Glyph(&doneAfter{Context: context.Background(), checks: 1}, Code{Bytes: []byte{'A'}, Value: 'A'})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Glyph = %+v, %v; want context.Canceled", g, err)
	}
}
