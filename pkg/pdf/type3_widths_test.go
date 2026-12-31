package pdf

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestType3GlyphAdvance pins how far a glyph of a Type 3 font moves the one after
// it, in the text read and in the page drawn: by what /Widths states, 0 included,
// by 0 for a code outside it, and by the wx of its description in a font without
// /Widths (ISO 32000-1, 9.6.5, Tables 112 and 113).
func TestType3GlyphAdvance(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, widths string
		wx           int
		want         float64 // points the glyph between the squares takes
	}{
		{"a stated 0", "/Widths [100 0]", 0, 0},
		{"a stated 0 against a wx", "/Widths [100 0]", 60, 0},
		{"a stated width against a wx", "/Widths [100 20]", 60, 2},
		{"a code outside /Widths", "/Widths [100]", 0, 0},
		{"a code outside /Widths against a wx", "/Widths [100]", 60, 0},
		{"no /Widths", "", 60, 6},
		{"an entry that is no number", "/Widths [100 null]", 60, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Code a draws a square of 5 points, code b nothing.
			data := limitsPDF(
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 40] /Contents 4 0 R /Resources << /Font << /F 5 0 R >> >> >>",
				streamObj("", []byte("BT /F 10 Tf 20 20 Td (aba) Tj ET")),
				"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 0 0] /FontMatrix [0.01 0 0 0.01 0 0] /FirstChar 97 /LastChar 98 "+
					tc.widths+" /Encoding << /Differences [97 /a /b] >> /CharProcs << /a 6 0 R /b 7 0 R >> >>",
				streamObj("", []byte("100 0 0 0 50 50 d1 0 0 50 50 re f")),
				streamObj("", fmt.Appendf(nil, "%d 0 d0", tc.wx)),
			)
			r := openLimited(t, data, models.Limits{})
			defer r.Close()
			want := 30 + tc.want

			elements, err := r.ExtractTextElements(context.Background(), 1)
			if err != nil || len(elements) == 0 {
				t.Fatalf("ExtractTextElements = %v, %v", elements, err)
			}
			last := elements[len(elements)-1]
			if end := last.X + last.Width; math.Abs(end-(want+10)) > 1e-6 {
				t.Errorf("the text ends at x %v, want %v", end, want+10)
			}

			img, err := drawPage(context.Background(), r, 1, WithRenderDPI(72))
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range []int{int(want) - 1, int(want), int(want) + 4, int(want) + 5} {
				red, _, _, _ := img.At(x, 17).RGBA()
				if dark, in := red < 0x8000, x >= int(want) && x < int(want)+5; dark != in {
					t.Errorf("pixel %d is dark: %v, want the second square from %v", x, dark, want)
				}
			}
		})
	}
}
