package pdf

import (
	"image"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/render/page"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRenderImage_NamesTheRenderPixelLimit pins that a page past the render pixel
// budget names the field to raise in both colour models, a grey page group, whose
// sRGB canvas comes after it, included. The error is read before a [Reader]
// method names the limit: some callers of renderImage are not one.
func TestRenderImage_NamesTheRenderPixelLimit(t *testing.T) {
	t.Parallel()
	r := openLimited(t, onePagePDF("/Group << /S /Transparency /CS /DeviceGray >>", ""), models.Limits{MaxRenderPixels: 1000})
	t.Cleanup(func() { _ = r.Close() })
	pg, err := r.resolvePage(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []models.RenderColorModel{models.RenderRGB, models.RenderCMYK} {
		opts := page.Options{DPI: 72, CMYK: m == models.RenderCMYK, GroupSpace: m == models.RenderRGB}
		_, err := renderImage(t.Context(), r.doc, pg, m, opts, func(image.Image) error { return nil })
		wantLimit(t, err, "MaxRenderPixels")
	}
}
