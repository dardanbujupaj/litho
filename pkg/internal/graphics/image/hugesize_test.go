package image

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"
)

// TestHugeDimensionsAreTooLarge pins that a /Width and a /Height whose
// product, or whose row, passes an int64 are refused as too large by every
// reading, rather than wrapped into a size that fits the budget.
func TestHugeDimensionsAreTooLarge(t *testing.T) {
	t.Parallel()

	for _, size := range [][2]int64{
		{1 << 32, 1 << 32},
		{1 << 62, 4},
		{16, 1 << 60},
		{1 << 62, 1},
		{1<<61 + 1, 1},
		{1<<63 - 1, 1<<63 - 1},
		{1<<63 - 1, 2},
	} {
		for _, bpc := range []int{1, 8, 16} {
			for _, space := range []string{"/DeviceGray", "/DeviceCMYK"} {
				t.Run(fmt.Sprintf("%dx%d at %d bits in %s", size[0], size[1], bpc, space), func(t *testing.T) {
					t.Parallel()
					dict := fmt.Sprintf("/Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent %d", size[0], size[1], space, bpc)
					ctx, doc, stream := maskDoc(t, dict, []byte{1, 2, 3, 4}, 0)
					if _, err := DecodeMask(ctx, doc, "M", stream); !errors.Is(err, ErrImageTooLarge) {
						t.Errorf("DecodeMask: %v, want ErrImageTooLarge", err)
					}
					if strconv.IntSize == 32 {
						// Such an int holds each side to 2^31-1: no product
						// wraps, and a row of 1-bit samples fits the budget.
						return
					}
					if _, err := DecodeMaskAt(ctx, doc, "M", stream, 2, 2); !errors.Is(err, ErrImageTooLarge) {
						t.Errorf("DecodeMaskAt: %v, want ErrImageTooLarge", err)
					}
					if _, _, err := ReduceImageAt(ctx, doc, "M", stream, 2, 2, doc.Limits().MaxImagePixels); !errors.Is(err, ErrImageTooLarge) {
						t.Errorf("ReduceImageAt: %v, want ErrImageTooLarge", err)
					}
				})
			}
		}
	}
}

// TestDecodeMaskAt_TallMaskOfShortData pins that the rows a mask's data lacks
// cost what the reduced grid holds, whatever /Height states.
func TestDecodeMaskAt_TallMaskOfShortData(t *testing.T) {
	t.Parallel()

	ctx, doc, stream := maskDoc(t, "/Subtype /Image /Width 1 /Height 1125899906842624 /ColorSpace /DeviceGray /BitsPerComponent 8 /Decode [1 0]", []byte{0}, 0)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	img, err := DecodeMaskAt(ctx, doc, "M", stream, 1, 4)
	if err != nil {
		t.Fatalf("DecodeMaskAt: %v", err)
	}
	for y := range 4 {
		if got := grey(t, img, 0, y); got != 255 {
			t.Errorf("row %d = %d, want the 255 a zero sample decodes to", y, got)
		}
	}
}
