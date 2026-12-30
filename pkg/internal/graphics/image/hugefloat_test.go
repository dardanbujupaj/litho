package image

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// Go leaves the conversion of a NaN or of a float past the integer's range to
// the platform, so each test of this file pins the reading every platform
// gives.

// TestCalSpace_EncodesNaNAsBlack pins the reading of a colour the conversion
// matrix takes to no number: a white point whose first Bradford cone response
// is 0, which the matrix divides by, makes 0 times an infinity of it.
func TestCalSpace_EncodesNaNAsBlack(t *testing.T) {
	t.Parallel()

	const white = "/WhitePoint [0.000000429002346060524 1 1.65056]"
	ctx, doc, page := managedPDF(t, "", "[/CalRGB << "+white+" >>]", "", 1, []byte{0, 0, 0})
	wantPixels(t, ctx, doc, page, [3]int{0, 0, 0})

	cs := &calSpace{encoded: new([linearSteps + 1]uint8)}
	cs.encoded[0], cs.encoded[linearSteps] = 7, 9
	for _, tc := range []struct {
		v    float64
		want uint8
	}{
		{math.NaN(), 7},
		{math.Inf(-1), 7},
		{-1, 7},
		{0, 7},
		{1, 9},
		{2, 9},
		{math.Inf(1), 9},
	} {
		if got := cs.encode(tc.v); got != tc.want {
			t.Errorf("encode(%v) = %d, want %d", tc.v, got, tc.want)
		}
	}
}

// TestIndexedPalette_HugeHivalIsRefused pins that an /Indexed hival past
// every integer is refused as one above 255 is.
func TestIndexedPalette_HugeHivalIsRefused(t *testing.T) {
	t.Parallel()

	for _, hival := range []string{"256", "3000000000.0", "1" + strings.Repeat("0", 40) + ".0"} {
		ctx, doc, page := managedPDF(t, "", "[/Indexed /DeviceRGB "+hival+" <000000FFFFFF>]", "", 1, []byte{1})
		if _, err := DecodeImage(ctx, doc, page, "Im0"); err == nil || !strings.Contains(err.Error(), "no readable color table") {
			t.Errorf("hival %s: %v, want a colour table that cannot be read", hival, err)
		}
	}
}

// TestAnnotationIsInvisible_HugeFlags pins the reading of annotation flags
// past every integer: every flag set above, none below.
func TestAnnotationIsInvisible_HugeFlags(t *testing.T) {
	t.Parallel()

	ctx, doc, _ := managedPDF(t, "", "/DeviceGray", "", 1, []byte{0})
	for _, tc := range []struct {
		flags ast.PdfReal
		want  bool
	}{{2, true}, {4, false}, {1e40, true}, {-1e40, false}} {
		if got := annotationIsInvisible(ctx, doc, ast.PdfDict{"F": tc.flags}); got != tc.want {
			t.Errorf("/F %v: invisible = %t, want %t", fmt.Sprint(tc.flags), got, tc.want)
		}
	}
}
