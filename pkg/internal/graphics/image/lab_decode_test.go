package image

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestDecodeLabImageAppliesDecode checks that the /Decode array of an image in a
// Lab space maps its samples to the values of the space (ISO 32000-1, 8.9.5.2,
// Table 90): the default one changes nothing, and another reads a sample as the
// default reads the one of the same value.
func TestDecodeLabImageAppliesDecode(t *testing.T) {
	t.Parallel()

	const cs = "[/Lab << /WhitePoint [0.9505 1 1.089] /Range [-128 127 -128 127] >>]"
	pixel := func(decode string, samples ...byte) [3]uint32 {
		ctx, doc, page := managedPDF(t, "", cs, decode, 1, samples)
		img, err := DecodeImage(ctx, doc, page, ast.PdfName("Im0"))
		if err != nil {
			t.Fatalf("%s: DecodeImage: %v", decode, err)
		}
		r, g, b, _ := img.At(0, 0).RGBA()
		return [3]uint32{r >> 8, g >> 8, b >> 8}
	}
	for _, tc := range []struct {
		name, decode string
		sample, as   []byte
	}{
		{"the default", "/Decode [0 100 -128 127 -128 127]", []byte{60, 100, 160}, []byte{60, 100, 160}},
		{"lightness inverted", "/Decode [100 0 -128 127 -128 127]", []byte{60, 100, 160}, []byte{195, 100, 160}},
		{"every component inverted", "/Decode [100 0 127 -128 127 -128]", []byte{60, 100, 160}, []byte{195, 155, 95}},
		{"clipped to /Range", "/Decode [0 100 -500 -400 0 0]", []byte{60, 100, 160}, []byte{60, 0, 128}},
		{"too short to read", "/Decode [100 0]", []byte{60, 100, 160}, []byte{60, 100, 160}},
	} {
		if got, want := pixel(tc.decode, tc.sample...), pixel("", tc.as...); got != want {
			t.Errorf("%s: %v, want %v", tc.name, got, want)
		}
	}
}
