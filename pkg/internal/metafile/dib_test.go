package metafile

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/dib"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// TestDIBDecode_ChargesAnEmbeddedPicture locks that the PNG picture a
// BI_PNG bitmap embeds is charged while it decodes, beside the bitmap's
// pixels its caller charged: under a budget that holds the pixels alone
// the bitmap is refused, and one that holds both leaves only the pixels
// charged.
func TestDIBDecode_ChargesAnEmbeddedPicture(t *testing.T) {
	t.Parallel()
	const w, h = 256, 256
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	header := le(uint32(40), int32(w), int32(h), uint16(1), uint16(0), uint32(5), uint32(0), int32(0), int32(0), uint32(0), uint32(0)) // BI_PNG
	d, err := dib.Parse(header, buf.Bytes(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		budget int64
		fits   bool
	}{{w*h*4 + 1<<10, false}, {2*w*h*4 + 1<<10, true}} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: tc.budget})
		if err := mem.Charge(w*h*4, "bitmap"); err != nil {
			t.Fatal(err)
		}
		_, err := decodeDIB(ctx, d, false)
		if tc.fits != (err == nil) || !tc.fits && !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("budget %d: %v", tc.budget, err)
		}
		if tc.fits && mem.Held() != w*h*4 {
			t.Errorf("budget %d: %d bytes held", tc.budget, mem.Held())
		}
		done()
	}
}

// TestParse_BoundsTheBitmapsOfAPicture checks that a picture's bitmaps are
// decoded up to [bitmapPictures] times the pixel cap in all, and the rest
// left out with one warning.
func TestParse_BoundsTheBitmapsOfAPicture(t *testing.T) {
	bmi := le(uint32(40), int32(10), int32(10), uint16(1), uint16(1), uint32(0), uint32(0), int32(0), int32(0), uint32(0), uint32(0), uint32(0), uint32(0xFFFFFF))
	bits := make([]byte, 40)
	e := newEMF(100, 100)
	for range bitmapPictures + 3 {
		e.add(emrStretchDIBits, int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(10), int32(10),
			uint32(80), uint32(len(bmi)), uint32(80+len(bmi)), uint32(len(bits)), uint32(0), uint32(ropSrcCopy), int32(40), int32(30), bmi, bits)
	}
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxImagePixels: 100})
	defer done()
	pic, err := Parse(ctx, e.bytes(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(leaves(pic.frags)); n != bitmapPictures {
		t.Errorf("%d bitmaps drawn, want %d", n, bitmapPictures)
	}
	if w := pic.Warnings(); len(w) != 1 || w[0].Code != warn.LimitReached {
		t.Errorf("warnings %v, want one of a limit", w)
	}
}

// TestParse_BlendsRasterOperationsOnPaper checks the raster operations that
// read what lies beneath a bitmap: those whose result on white is not the
// bitmap itself, OR, XOR and an inversion, are blended on paper.
func TestParse_BlendsRasterOperationsOnPaper(t *testing.T) {
	bmi := le(uint32(40), int32(1), int32(1), uint16(1), uint16(1), uint32(0), uint32(0), int32(0), int32(0), uint32(0), uint32(0), uint32(0), uint32(0xFFFFFF))
	bits := make([]byte, 4)
	for _, tc := range []struct {
		rop   uint32
		blend typeset.BlendMode
		paper bool
	}{
		{ropSrcPaint, typeset.BlendLighten, true},
		{ropSrcInvert, typeset.BlendDifference, true},
		{ropDstInvert, typeset.BlendDifference, true},
		{ropSrcAnd, typeset.BlendMultiply, false},
	} {
		e := newEMF(100, 100).add(emrStretchDIBits, int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(1), int32(1),
			uint32(80), uint32(len(bmi)), uint32(80+len(bmi)), uint32(len(bits)), uint32(0), tc.rop, int32(40), int32(30), bmi, bits)
		var got *typeset.Group
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				if g, ok := f.(*typeset.Group); ok {
					if g.Blend != typeset.BlendNormal {
						got = g
					}
					walk(g.Content)
				}
			}
		}
		walk(parseOK(t, e.bytes()).frags)
		if got == nil || got.Blend != tc.blend || got.OnPaper != tc.paper {
			t.Errorf("operation %#08x: group %+v, want blend %d, on paper %t", tc.rop, got, tc.blend, tc.paper)
		}
	}
}
