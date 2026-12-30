package pdf

import (
	"context"
	"fmt"
	"image"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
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

// TestAListingReadsEveryForm pins that the images and the colours of a page are
// listed however deep its forms nest, whatever MaxFormDepth says, and that a call
// fails past the depth its stack is safe at, where it would leave some out.
func TestAListingReadsEveryForm(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		forms int
		fails bool
	}{{3, false}, {limits.MaxFormDepthCeiling, false}, {limits.MaxFormDepthCeiling + 1, true}} {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /XObject << /X 5 0 R >> >> >>",
			streamObj("", []byte("/X Do")),
		}
		for i := range tc.forms {
			name := "X"
			if i == tc.forms-1 {
				name = "Deep"
			}
			objs = append(objs, streamObj(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /XObject << /%s %d 0 R >> >>", name, 6+i), []byte("/"+name+" Do")))
		}
		objs = append(objs, streamObj("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray", []byte{0}))
		r := openLimited(t, limitsPDF(objs...), models.Limits{MaxFormDepth: 2})
		defer r.Close()
		images, listErr := r.ExtractImages(ctx, 1)
		colors, colorErr := r.ExtractColorSpaces(ctx, 1)
		_, err := r.DecodeImage(ctx, 1, "Deep")
		if tc.fails {
			if err == nil || listErr == nil || colorErr == nil {
				t.Errorf("%d forms: DecodeImage %v, ExtractImages %v, ExtractColorSpaces %v; want three errors", tc.forms, err, listErr, colorErr)
			}
		} else if err != nil || listErr != nil || colorErr != nil || len(images) != 1 || len(colors) != 1 {
			t.Errorf("%d forms: %v; %d images, %v; %d color spaces, %v", tc.forms, err, len(images), listErr, len(colors), colorErr)
		}
	}
}

// TestAnImageReadsItsTintTableOnce pins that drawing an image decodes the sample
// table of its tint transform once: a second copy would double the memory of the
// largest table a stream budget allows.
func TestAnImageReadsItsTintTableOnce(t *testing.T) { //nolint:paralleltest // it counts what the process allocates.
	const table = 1 << 24
	data := limitsPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /XObject << /X 5 0 R >> >> >>",
		streamObj("", []byte("100 0 0 100 0 0 cm /X Do")),
		streamObj("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace [/DeviceN [/A /B /C] /DeviceGray 6 0 R]", []byte("abc")),
		streamObj("/FunctionType 0 /Domain [0 1 0 1 0 1] /Range [0 1] /Size [256 256 256] /BitsPerSample 8 /Filter /FlateDecode", deflated(t, make([]byte, table))),
	)
	r := openLimited(t, data, models.Limits{})
	defer r.Close()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := r.RenderPage(context.Background(), 1, func(image.Image) error { return nil }, WithRenderDPI(36)); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	// The decoder reads the table into blocks, then copies them into one slice.
	if got := after.TotalAlloc - before.TotalAlloc; got < table || got > 5*table/2 {
		t.Errorf("drawing the image allocates %d MiB for a table of %d", got>>20, table>>20)
	}
}
