package writer

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestRecompressImagesLeavesSizesThatOverflow locks images whose stated
// width and height, as 64-bit integers, multiply past 2^63: a product that
// wraps to the length of the data must not pass for the size of the image,
// since the pass would then allocate a row of the stated width.
func TestRecompressImagesLeavesSizesThatOverflow(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		width, height ast.PdfInt
		data          []byte
	}{
		"product of 0":            {1 << 62, 4, nil},
		"product of one pixel":    {7905747460161236407, 7, []byte{1, 2, 3}},
		"product of 0, both wide": {1 << 32, 1 << 32, nil},
	} {
		dict := ast.PdfDict{
			"Type": ast.PdfName("XObject"), "Subtype": ast.PdfName("Image"),
			"Width": c.width, "Height": c.height,
			"ColorSpace": ast.PdfName("DeviceRGB"), "BitsPerComponent": ast.PdfInt(8),
		}
		if stats, _ := recompressOne(t, dict, c.data, ImageRecompression{}); stats.Images != 0 {
			t.Errorf("%s: %d images re-encoded, want the image left as it is", name, stats.Images)
		}
	}
}
