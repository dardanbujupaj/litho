package typography

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestType3GlyphPaintingAFormInItsOwnFont bounds glyph a of a Type 3 font,
// object 5, by the Helvetica a it shows and the box of the form it paints,
// object 7, which shows a in object 5 again, itself or, in the second
// document, through a glyph of another Type 3 font, object 9, that paints it.
func TestType3GlyphPaintingAFormInItsOwnFont(t *testing.T) {
	t.Parallel()
	stream := func(dict, data string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
	}
	font := func(form int) string {
		return "<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << /a 6 0 R >> " +
			"/Encoding << /Type /Encoding /Differences [97 /a] >> /FirstChar 97 /LastChar 97 /Widths [1000] " +
			fmt.Sprintf("/Resources << /Font << /H 8 0 R >> /XObject << /X %d 0 R >> >> >>", form)
	}
	form := func(font int) string {
		return stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [-100 -100 500 700] /Resources << /Font << /N %d 0 R >> >>", font),
			"BT /N 1000 Tf (a) Tj ET")
	}
	for name, shown := range map[string]int{"itself": 5, "through another font": 9} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var b bytes.Buffer
			b.WriteString("%PDF-1.7\n")
			for i, obj := range []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /N 5 0 R >> >> >>",
				stream("", "BT /N 10 Tf 100 400 Td (a) Tj ET"),
				font(7),
				stream("", "1000 0 d0 /X Do BT /H 10 Tf (a) Tj ET"),
				form(shown),
				"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
				font(10),
				form(5),
			} {
				fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
			}
			b.WriteString("trailer\n<< /Size 11 /Root 1 0 R >>\n%%EOF\n")
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			doc, err := document.NewDocument(ctx, bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
			if err != nil {
				t.Fatal(err)
			}
			elements, err := pageElements(ctx, doc)
			if err != nil || ctx.Err() != nil || len(elements) != 1 {
				t.Fatalf("%d elements, %v, %v", len(elements), err, ctx.Err())
			}
			for i, v := range elements[0].InkBox {
				if want := [4]float64{99, 399, 105, 407}; math.Abs(v-want[i]) > 0.01 {
					t.Fatalf("glyph ink %v, want %v", elements[0].InkBox, want)
				}
			}
		})
	}
}
