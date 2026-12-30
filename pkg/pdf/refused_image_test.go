package pdf

import (
	"context"
	"image"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// deviceNPDF returns a page drawing an image of width x 1 pixels of colorants
// tints, no two alike, through a tint transform sampled at two points for each.
func deviceNPDF(colorants, width int) []byte {
	tints := make([]byte, colorants*width)
	for x := range width {
		for c := range colorants {
			tints[colorants*x+c] = byte(1 + x) //nolint:gosec // G115: a test image is under 255 pixels wide.
		}
	}
	var names strings.Builder
	for i := range colorants {
		names.WriteString(" /Ink" + string(rune('A'+i)))
	}
	return limitsPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /XObject << /Im 5 0 R >> >> >>",
		streamObj("", []byte("100 0 0 100 0 0 cm /Im Do")),
		streamObj("/Type /XObject /Subtype /Image /Width "+strconv.Itoa(width)+" /Height 1 /BitsPerComponent 8 /ColorSpace [/DeviceN ["+names.String()+"] /DeviceGray 6 0 R]", tints),
		streamObj("/FunctionType 0 /Domain ["+strings.Repeat("0 1 ", colorants)+"] /Range [0 1] /Size ["+strings.Repeat("2 ", colorants)+"] /BitsPerSample 1", make([]byte, 1<<colorants/8)),
	)
}

// TestADeviceNImageIsDrawnOrRefused pins that an image of 14 colorants decodes,
// and that one whose tint transform takes more work than MaxImagePixels admits
// fails the page rather than leave it.
func TestADeviceNImageIsDrawnOrRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	draw := func(data []byte, pixels int64) (report models.RenderReport, drawErr, decodeErr error) {
		r := openLimited(t, data, models.Limits{MaxImagePixels: pixels})
		defer r.Close()
		report, drawErr = r.RenderPageReport(ctx, 1, func(image.Image) error { return nil }, WithRenderDPI(36))
		_, decodeErr = r.DecodeImage(ctx, 1, "Im")
		return report, drawErr, decodeErr
	}
	report, drawErr, decodeErr := draw(deviceNPDF(14, 3), 0)
	if drawErr != nil || decodeErr != nil || report.Skipped > 0 {
		t.Errorf("14 colorants: RenderPage %v, DecodeImage %v, %+v", drawErr, decodeErr, report)
	}
	_, drawErr, decodeErr = draw(deviceNPDF(8, 5), 100)
	checkNamesLimit(t, "RenderPage", "MaxImagePixels", drawErr)
	checkNamesLimit(t, "DecodeImage", "MaxImagePixels", decodeErr)
	if _, drawErr, decodeErr = draw(deviceNPDF(8, 5), 400); drawErr != nil || decodeErr != nil {
		t.Errorf("with the limit raised: RenderPage %v, DecodeImage %v", drawErr, decodeErr)
	}
}
