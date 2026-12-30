package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/models"
)

// TestFlattenTransparency_ReportsTheImagesReduced pins the image
// counts of a flattened page: a 100 by 100 grey image under constant alpha
// 0.5, which flattening composites, read under an image budget of 2,500
// pixels is drawn reduced when its samples are raw, Flate or those of a baseline
// JPEG, and refuses the flattening when it is a JPEG of no rows, which no
// reading reduces; under the default budget it is neither. A soft mask past the
// budget is read reduced too, and its image drawn. The refusal of the reading at
// full size does not end the flattening ([limits.Whole]): each is read again.
func TestFlattenTransparency_ReportsTheImagesReduced(t *testing.T) {
	t.Parallel()
	gray := bytes.Repeat([]byte{0x80}, 100*100)
	raw := fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width 100 /Height 100 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n%s\nendstream", len(gray), gray)
	grayImage := func(dict string, data []byte) string {
		return streamObj("/Type /XObject /Subtype /Image /Width 100 /Height 100 /ColorSpace /DeviceGray /BitsPerComponent 8 "+dict, data)
	}
	baseline := imagetest.JPEG(image.NewGray(image.Rect(0, 0, 100, 100)), imagetest.JPEGOptions{Components: 1})
	jpeg := "<< /Type /XObject /Subtype /Image /Width 100 /Height 100 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode /Length 4 >>\nstream\n\xff\xd8\xff\xd9\nendstream"
	for _, tc := range []struct {
		name    string
		object  string
		lim     models.Limits
		reduced int
		refused bool
	}{
		{"a raw image past the budget", raw, models.Limits{MaxImagePixels: 2500}, 1, false},
		{"a Flate image past the budget", grayImage("/Filter /FlateDecode", deflated(t, gray)), models.Limits{MaxImagePixels: 2500}, 1, false},
		{"a Flate image with a predictor past the budget", grayImage("/Filter /FlateDecode /DecodeParms << /Predictor 2 /Columns 100 >>", deflated(t, gray)), models.Limits{MaxImagePixels: 2500}, 1, false},
		{"a baseline JPEG past the budget", grayImage("/Filter /DCTDecode", baseline), models.Limits{MaxImagePixels: 2500}, 1, false},
		{"a soft mask past the budget", streamObj("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /SMask 6 0 R", gray[:1]), models.Limits{MaxImagePixels: 2500}, 0, false},
		{"a JPEG of no rows past the budget", jpeg, models.Limits{MaxImagePixels: 2500}, 0, true},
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
				tc.object,
				raw, // the soft mask of the image that names one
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
