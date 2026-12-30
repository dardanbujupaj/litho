package colorconv

import (
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// onePage are the catalog, the page tree and the page of a document of one page.
var onePage = []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>"}

// TestCacheKeepsAWrittenOutSpace pins that a space written out in the resources,
// its colour table or its colorants' names making it kilobytes long, is read
// once, and told apart from one that differs in its last byte.
func TestCacheKeepsAWrittenOutSpace(t *testing.T) {
	t.Parallel()
	ctx, doc, page := buildPDF(t, onePage)
	indexed := func(last byte) ast.PdfObject {
		table := []byte(strings.Repeat("\x80", 4*256))
		table[len(table)-1] = last
		return ast.PdfArray{ast.PdfName("Indexed"), ast.PdfName("DeviceCMYK"), ast.PdfInt(255), ast.PdfString(table)}
	}
	built := 0
	cache := &Cache{Built: func(int64) { built++ }}
	last := []float64{255}
	red := func(space ast.PdfObject) float32 {
		conv, err := ForObject(ctx, doc, space, nil, Options{Cache: cache, Page: page.Dict})
		if err != nil {
			t.Fatal(err)
		}
		r, _, _ := conv.RGB(last)
		return r
	}
	inkless := red(indexed(0))
	for range 3 {
		if red(indexed(0)) != inkless {
			t.Error("a kept space converts to another colour")
		}
	}
	if red(indexed(255)) == inkless {
		t.Error("two tables that differ in one byte share a converter")
	}
	if built != 2 {
		t.Errorf("two spaces were read %d times", built)
	}
}

// TestCacheHoldsItsLimit pins that the converters kept hold no more than the
// limit, a sampled tint transform's table counted, and that a space that made room
// is read again, to the same colour.
func TestCacheHoldsItsLimit(t *testing.T) {
	t.Parallel()
	const spaces, samples = 12, 1 << 20
	objs := append(slices.Clone(onePage), streamObj("/FunctionType 0 /Domain [0 1] /Range [0 1] /Size [1048576] /BitsPerSample 8", strings.Repeat("\x33", samples)))
	ctx, doc, _ := buildPDF(t, objs)
	var read int64
	cache := &Cache{Limit: 24 * samples, Built: func(n int64) { read += n }}
	for range 2 {
		for i := range spaces {
			space := ast.PdfArray{ast.PdfName("Separation"), ast.PdfName("Spot" + string(rune('A'+i))), ast.PdfName("DeviceGray"), ast.PdfIndirectRef{ObjectNum: 4}}
			conv, err := ForObject(ctx, doc, space, nil, Options{Cache: cache})
			if err != nil {
				t.Fatal(err)
			}
			if r, _, _ := conv.RGB([]float64{0.5}); level(r) != 0x33 {
				t.Errorf("space %d converts to %d, want %d", i, level(r), 0x33)
			}
			if held := cache.recent.Held(); held > cache.Limit {
				t.Fatalf("the cache holds %d bytes after space %d, more than %d", held, i, cache.Limit)
			}
		}
	}
	if read < 2*spaces*8*samples { // kept as float64
		t.Errorf("%d bytes read, want each table twice", read)
	}
}
