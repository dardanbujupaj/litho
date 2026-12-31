package flatten

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/page"
	"github.com/gotenberg/litho/pkg/models"
)

// TestFlattenCountsTheImagesItDrawsReduced pins that a composite drawing an
// image past MaxImagePixels from a reduced reading counts it, and that one
// the reading cannot reduce, a JPEG, refuses the page: a 100 by 100 grey
// image under constant alpha 0.5, which flattening composites, read under an
// image budget of 2,500 pixels.
func TestFlattenCountsTheImagesItDrawsReduced(t *testing.T) {
	t.Parallel()
	gray := bytes.Repeat([]byte{0x80}, 100*100)
	for _, tc := range []struct {
		name    string
		image   string
		refused bool
	}{
		{"a raw image", stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width 100 /Height 100 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d", len(gray)), string(gray)), false},
		{"a JPEG", stream("/Type /XObject /Subtype /Image /Width 100 /Height 100 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode", "\xff\xd8\xff\xd9"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := pagePDF(200, "/ExtGState << /A << /ca 0.5 /CA 0.5 >> >> /XObject << /Im 5 0 R >>",
				"/A gs q 100 0 0 100 50 50 cm /Im Do Q", tc.image)
			report, err := flattenWith(t, data, models.Limits{MaxImagePixels: 2500})
			if tc.refused {
				if !errors.Is(err, page.ErrTooLarge) || limits.Field(err) != "MaxImagePixels" {
					t.Fatalf("Document() = %v, want page.ErrTooLarge naming MaxImagePixels", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Document: %v", err)
			}
			if len(report.Pages) != 1 || report.Pages[0].Regions == 0 {
				t.Fatalf("report %+v, want the page composited", report.Pages)
			}
			if p := report.Pages[0]; p.ReducedImages != 1 || p.SkippedImages != 0 {
				t.Errorf("reduced %d, skipped %d; want 1 and 0", p.ReducedImages, p.SkippedImages)
			}
		})
	}
}
