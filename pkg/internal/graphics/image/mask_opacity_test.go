package image

import (
	"bytes"
	"fmt"
	"image"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// grayIntent is a catalog entry naming object 5 as the profile of a Gray
// output intent.
const grayIntent = "/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1 /DestOutputProfile 5 0 R >>]"

// TestDecodeMask_ReadsOpacityAsItIs pins that no profile and no CIE-based
// space changes the samples of a mask, which hold opacity and not colour
// (ISO 32000-1, 11.6.5.3), where the same samples in an image are colours
// and do go through them.
func TestDecodeMask_ReadsOpacityAsItIs(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, catalog, cs string }{
		{"DeviceGray under a Gray output intent", grayIntent, "/DeviceGray"},
		{"ICCBased", "", "[/ICCBased 5 0 R]"},
		{"CalGray", "", "[/CalGray << /WhitePoint [0.9505 1 1.089] /Gamma 3 >>]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			samples := []byte{0, 100, 200, 255}
			ctx, doc, page := managedPDF(t, tc.catalog, tc.cs, "", len(samples), samples,
				profileObj(1, flatProfile("GRAY", 25)))
			stream, _, err := lookupImage(ctx, doc, page, "Im0")
			if err != nil {
				t.Fatalf("lookupImage: %v", err)
			}
			mask, err := DecodeMask(ctx, doc, "Im0", stream)
			if err != nil {
				t.Fatalf("DecodeMask: %v", err)
			}
			if g, ok := mask.(*image.Gray); !ok || !bytes.Equal(g.Pix, samples) {
				t.Errorf("mask = %v, want the samples %v", mask, samples)
			}
			img, err := DecodeImage(ctx, doc, page, "Im0")
			if err != nil {
				t.Fatalf("DecodeImage: %v", err)
			}
			if g, ok := img.(*image.Gray); ok && bytes.Equal(g.Pix, samples) {
				t.Error("the image reads its samples through no colour space")
			}
		})
	}
}

// TestDecodeImage_MatteUnderAGrayOutputIntent pins that a /Matte is undone by
// the opacity the soft mask holds, not by that opacity read as a colour of
// the document's Gray output intent.
func TestDecodeImage_MatteUnderAGrayOutputIntent(t *testing.T) {
	t.Parallel()

	const opacity = 200
	mask := fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray"+
		" /BitsPerComponent 8 /Matte [0 0 0] /Length 1 >>\nstream\n%s\nendstream", []byte{opacity})
	ctx, doc, page := managedPDF(t, grayIntent, "/DeviceRGB", "/SMask 6 0 R", 1, []byte{100, 50, 0},
		profileObj(1, flatProfile("GRAY", 25)), mask)
	// c = m + (c' - m) / a, with a black matte.
	wantPixels(t, ctx, doc, page, [3]int{100 * 255 / opacity, 50 * 255 / opacity, 0})
}

// TestDecodeMaskAt_ReducedUnderAGrayOutputIntent pins that a mask past the
// image budget, read reduced, holds the opacity the whole reading holds.
func TestDecodeMaskAt_ReducedUnderAGrayOutputIntent(t *testing.T) {
	t.Parallel()

	samples := bytes.Repeat([]byte{200}, 16)
	ctx, doc, page := managedPDF(t, grayIntent, "/DeviceGray", "", len(samples), samples,
		profileObj(1, flatProfile("GRAY", 25)))
	stream, err := document.ResolveStream(ctx, doc, page.DrawResources["XObject"].(ast.PdfDict)["Im0"])
	if err != nil {
		t.Fatalf("ResolveStream: %v", err)
	}
	whole, err := DecodeMask(ctx, doc, "Im0", stream)
	if err != nil {
		t.Fatalf("DecodeMask: %v", err)
	}
	reduced, err := reduceMask(ctx, doc, "Im0", stream, len(samples), 1, 4, 1)
	if err != nil {
		t.Fatalf("reduceMask: %v", err)
	}
	if w, r := whole.At(0, 0), reduced.At(0, 0); w != r {
		t.Errorf("whole mask reads %v, reduced %v", w, r)
	}
}
