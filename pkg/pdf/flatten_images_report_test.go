package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestFlattenTransparency_ReportsTheImagesReduced pins the image
// counts of a flattened page: a 100 by 100 grey image under constant alpha
// 0.5, which flattening composites, read under an image budget of 2,500
// pixels is drawn reduced when its samples are raw and refuses the
// flattening when it is a JPEG, which no reading reduces; under the default
// budget it is neither.
func TestFlattenTransparency_ReportsTheImagesReduced(t *testing.T) {
	t.Parallel()
	gray := bytes.Repeat([]byte{0x80}, 100*100)
	raw := fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width 100 /Height 100 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n%s\nendstream", len(gray), gray)
	jpeg := "<< /Type /XObject /Subtype /Image /Width 100 /Height 100 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode /Length 4 >>\nstream\n\xff\xd8\xff\xd9\nendstream"
	for _, tc := range []struct {
		name    string
		image   string
		lim     models.Limits
		reduced int
		refused bool
	}{
		{"a raw image past the budget", raw, models.Limits{MaxImagePixels: 2500}, 1, false},
		{"a JPEG past the budget", jpeg, models.Limits{MaxImagePixels: 2500}, 0, true},
		{"a raw image within the budget", raw, models.Limits{}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			data := buildPDF([]string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /ExtGState << /A << /ca 0.5 /CA 0.5 >> >> /XObject << /Im 5 0 R >> >> /Contents 4 0 R >>",
				"<< /Length 37 >>\nstream\n/A gs q 100 0 0 100 50 50 cm /Im Do Q\nendstream",
				tc.image,
			})
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithLimits(tc.lim))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			w := NewWriter(r)
			defer w.Close()
			report, err := w.FlattenTransparency(ctx)
			if tc.refused {
				var limit *LimitError
				if !errors.Is(err, ErrTransparencyFlatteningRefused) || !errors.Is(err, ErrRenderTooLarge) || !errors.As(err, &limit) || limit.Field != "MaxImagePixels" {
					t.Fatalf("FlattenTransparency() = %v, want a refusal naming MaxImagePixels", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("FlattenTransparency: %v", err)
			}
			if len(report.Pages) != 1 || report.Pages[0].Regions == 0 {
				t.Fatalf("report %+v, want the page composited", report.Pages)
			}
			if p := report.Pages[0]; p.ReducedImages != tc.reduced || p.SkippedImages != 0 {
				t.Errorf("reduced %d, skipped %d; want %d and 0", p.ReducedImages, p.SkippedImages, tc.reduced)
			}
		})
	}
}
