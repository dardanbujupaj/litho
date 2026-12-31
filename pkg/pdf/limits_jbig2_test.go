package pdf

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestLimits_JBIG2MaskBoundedByBytes pins that the image budget bounds a
// JBIG2 bitmap by the bytes it holds, one bit a pixel, rather than by its
// pixels. The mask is the 52x66 page of the JBIG2Decode example of ISO
// 32000-1, 7.4.7: 3432 pixels in 462 bytes. A budget of 2000 pixels scales
// the bitmap cap to 2000 bytes, and the pixels the codec may decode in total
// to 16,000, so the mask, past the budget in pixels, is read reduced and its
// image drawn; a budget of 400 pixels scales the cap below the mask's bytes,
// so the mask cannot be read and the render fails, rather than paint its
// image unmasked.
func TestLimits_JBIG2MaskBoundedByBytes(t *testing.T) {
	t.Parallel()

	page, errP := os.ReadFile("../internal/filter/jbig2/testdata/iso32000_jbig2_page.jb2")
	globals, errG := os.ReadFile("../internal/filter/jbig2/testdata/iso32000_jbig2_globals.jb2")
	if errP != nil || errG != nil {
		t.Fatalf("reading the example: %v %v", errP, errG)
	}
	data := limitsPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 52 66] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 7 0 R >>",
		streamObj("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Mask 5 0 R", []byte{0}),
		streamObj("/Type /XObject /Subtype /Image /Width 52 /Height 66 /ImageMask true /BitsPerComponent 1"+
			" /Filter /JBIG2Decode /DecodeParms << /JBIG2Globals 6 0 R >>", page),
		streamObj("", globals),
		streamObj("", []byte("q 52 0 0 66 0 0 cm /Im0 Do Q")),
	)

	dark := func(maxImagePixels int64) int {
		t.Helper()
		r := openLimited(t, data, models.Limits{MaxImagePixels: maxImagePixels})
		defer r.Close()
		img, err := drawPage(context.Background(), r, 1, WithRenderDPI(72))
		if err != nil {
			t.Fatalf("RenderPage under %d pixels: %v", maxImagePixels, err)
		}
		n := 0
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if r, _, _, _ := img.At(x, y).RGBA(); r>>8 < 128 {
					n++
				}
			}
		}
		return n
	}

	whole := dark(0)
	if whole == 0 || whole == 52*66 {
		t.Fatalf("default budget: %d dark pixels of %d, want the mask's shape", whole, 52*66)
	}
	if got := dark(2000); got == 0 || got == 52*66 {
		t.Errorf("budget of 2000 pixels: %d dark pixels of %d, want the mask read reduced (%d whole)", got, 52*66, whole)
	}
	r := openLimited(t, data, models.Limits{MaxImagePixels: 400})
	defer r.Close()
	_, err := drawPage(context.Background(), r, 1, WithRenderDPI(72))
	wantLimit(t, err, "MaxImagePixels")
}

// TestLimits_JBIG2MaskOfTheWholeBudgetIsDrawn pins that a stencil mask of one
// coded region is drawn, read reduced, as long as its bitmap is within the bytes
// the image budget admits: 280 x 280 pixels are 9800 bytes, under a budget of
// 10,000. One of 288 x 288, 10,368 bytes, is refused.
func TestLimits_JBIG2MaskOfTheWholeBudgetIsDrawn(t *testing.T) {
	t.Parallel()

	render := func(side int) error {
		size := binary.BigEndian.AppendUint32(nil, uint32(side)) //nolint:gosec // G115: a small test constant.
		size = append(size, size...)
		segment := func(number, kind byte, data []byte) []byte {
			head := []byte{0, 0, 0, number, kind, 0, 1, 0, 0, 0, byte(len(data))}
			return append(head, data...)
		}
		page := segment(0, 48, append(append([]byte(nil), size...), make([]byte, 11)...))
		// An immediate generic region of template 0 at its nominal pixels, whose
		// arithmetic data is empty.
		region := append(append([]byte(nil), size...), make([]byte, 9)...)
		region = append(region, 0, 3, 0xFF, 0xFD, 0xFF, 2, 0xFE, 0xFE, 0xFE)
		data := limitsPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 50 50] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>",
			streamObj(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ImageMask true /BitsPerComponent 1 /Filter /JBIG2Decode", side, side),
				append(page, segment(1, 38, region)...)),
			streamObj("", []byte("q 50 0 0 50 0 0 cm /Im0 Do Q")),
		)
		r := openLimited(t, data, models.Limits{MaxImagePixels: 10_000})
		defer r.Close()
		_, err := drawPage(context.Background(), r, 1, WithRenderDPI(72))
		return err
	}

	if err := render(280); err != nil {
		t.Errorf("a mask of 78,400 pixels in 9800 bytes: %v", err)
	}
	wantLimit(t, render(288), "MaxImagePixels")
}
