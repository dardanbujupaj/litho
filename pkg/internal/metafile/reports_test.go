package metafile

import (
	"context"
	"image/color"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// checker is a monochrome bitmap of 2 by 2 pixels: 0 and 1 bits in its top
// row, 1 and 0 below.
func checker() (bmi, bits []byte) {
	bmi = le(uint32(40), int32(2), int32(2), uint16(1), uint16(1), uint32(0), uint32(0), int32(0), int32(0), uint32(0), uint32(0), uint32(0), uint32(0xFFFFFF))
	return bmi, []byte{0x80, 0, 0, 0, 0x40, 0, 0, 0}
}

// TestParse_IsotropicWindowWithoutViewport checks that a window set in the
// isotropic mode maps onto the device's own size, y up, until a viewport
// is set.
func TestParse_IsotropicWindowWithoutViewport(t *testing.T) {
	e := newEMF(100, 100).
		add(emrSetMapMode, uint32(mmIsotropic)).
		add(emrSetWindowExtEx, int32(1000), int32(1000)).
		add(emrSetViewportOrgEx, int32(0), int32(100)).
		add(emrRectangle, int32(100), int32(200), int32(500), int32(400))
	ps := paths(parseOK(t, e.bytes()).frags)
	if len(ps) != 1 || !nearBox(bounds(ps[0]), box{10, 60, 50, 80}) {
		t.Fatalf("paths %v, want one over 10,60 to 50,80", ps)
	}
	e.add(emrSetViewportExtEx, int32(50), int32(-50)).add(emrRectangle, int32(100), int32(200), int32(500), int32(400))
	if ps = paths(parseOK(t, e.bytes()).frags); len(ps) != 2 || !nearBox(bounds(ps[1]), box{5, 80, 25, 90}) {
		t.Fatalf("paths %v, want the second over 5,80 to 25,90", ps)
	}
}

// tile returns the pixels of the pattern the last filled path of pic
// repeats.
func tile(t *testing.T, pic *Picture) func(x, y int) color.NRGBA {
	t.Helper()
	ps := paths(pic.frags)
	if len(ps) == 0 || ps[len(ps)-1].Fill == nil || ps[len(ps)-1].Fill.Tiling == nil {
		t.Fatalf("paths %v, want one filled with a pattern", ps)
	}
	img, err := ps[len(ps)-1].Fill.Tiling.Content[0].(*typeset.Image).Source.Decode(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return func(x, y int) color.NRGBA { return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA) }
}

// TestParse_MonochromePatternBrush checks that a pattern brush of a
// monochrome bitmap paints in the text and the background colours in force
// when it paints, and one of a bitmap with colours in those.
func TestParse_MonochromePatternBrush(t *testing.T) {
	bmi, bits := checker()
	wmf := func(style uint16) []byte {
		w := &wmfBuilder{bbox: [4]int16{0, 0, 100, 100}, inch: 72}
		w.add(metaDIBCreatePatternBrush, style, uint16(0), bmi, bits).
			add(metaSelectObject, uint16(0)).
			add(metaSetTextColor, uint32(0x0000FF)).
			add(metaSetBkColor, uint32(0xFF0000)).
			add(metaRectangle, int16(50), int16(50), int16(0), int16(0)).
			add(metaSetTextColor, uint32(0xFF0000)).
			add(metaSetBkColor, uint32(0x0000FF)).
			add(metaRectangle, int16(50), int16(50), int16(0), int16(0))
		return w.bytes()
	}
	e := newEMF(100, 100).
		add(emrCreateMonoBrush, uint32(1), uint32(0), uint32(32), uint32(len(bmi)), uint32(32+len(bmi)), uint32(len(bits)), bmi, bits).
		add(emrSelectObject, uint32(1)).
		add(emrSetTextColor, uint32(0x0000FF)).
		add(emrSetBkColor, uint32(0xFF0000)).
		add(emrRectangle, int32(0), int32(0), int32(50), int32(50))
	red, blue := color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255}
	black, white := color.NRGBA{A: 255}, color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	for _, tc := range []struct {
		name      string
		data      []byte
		zero, one color.NRGBA
	}{
		{"wmf, in its second colours", wmf(bsPattern), blue, red},
		{"wmf, with colours", wmf(bsDIBPattern), black, white},
		{"emf", e.bytes(), red, blue},
	} {
		pic := parseOK(t, tc.data)
		at := tile(t, pic)
		if at(0, 0) != tc.zero || at(1, 0) != tc.one || at(0, 1) != tc.one || at(1, 1) != tc.zero {
			t.Errorf("%s: pixels %v %v / %v %v, want %v for a 0 bit and %v for a 1 bit", tc.name, at(0, 0), at(1, 0), at(0, 1), at(1, 1), tc.zero, tc.one)
		}
		if w := pic.Warnings(); len(w) != 0 {
			t.Errorf("%s: warnings %v", tc.name, w)
		}
	}
}

// TestParse_ReportsWhatDrawsOtherwise checks that records left out, or
// drawn otherwise than they ask, leave one warning each.
func TestParse_ReportsWhatDrawsOtherwise(t *testing.T) {
	bmi, bits := checker()
	stretch := func(rop uint32) []any {
		return []any{int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(2), int32(2),
			uint32(80), uint32(len(bmi)), uint32(80 + len(bmi)), uint32(len(bits)), uint32(0), rop, int32(40), int32(30), bmi, bits}
	}
	rect := []any{int32(0), int32(0), int32(50), int32(50)}
	emf := func() *emfBuilder { return newEMF(100, 100) }
	wmf := func() *wmfBuilder { return &wmfBuilder{bbox: [4]int16{0, 0, 100, 100}, inch: 72} }
	clipped := func() *emfBuilder { return emf().add(emrExcludeClipRect, rect...) }
	font := logFont(-10, 400, "Ahem")
	copy(font[4:], le(int32(2)))
	for _, tc := range []struct {
		data   []byte
		effect warn.Effect
		want   string
	}{
		{emf().add(emrSetROP2, uint32(7)).add(emrRectangle, rect...).bytes(), warn.Approximated, "operation 7"},
		{emf().add(emrStretchDIBits, stretch(0x00440328)...).bytes(), warn.Approximated, "a bitmap under the raster operation 0x00440328"},
		{wmf().add(metaPatBlt, uint32(0x00A000C9), int16(10), int16(10), int16(0), int16(0)).bytes(), warn.Omitted, "a fill under the raster operation 0x00A000C9"},
		{emf().add(emrSetROP2, uint32(7)).add(emrSelectObject, uint32(0x80000005)).add(emrRectangle, rect...).bytes(), warn.Approximated, "operation 7"},
		{emf().add(emrSetROP2, uint32(7)).add(emrSelectObject, uint32(0x80000008)).add(emrRectangle, rect...).bytes(), warn.Approximated, "operation 7"},
		{clipped().add(emrExcludeClipRect, rect...).bytes(), warn.Approximated, "a clip of several shapes"},
		{clipped().add(emrOffsetClipRgn, int32(1), int32(1)).bytes(), warn.Approximated, "clip offset"},
		{clipped().add(emrSetMetaRgn).bytes(), warn.Approximated, "meta-region"},
		{emf().add(emrSetLayout, uint32(1)).bytes(), warn.Approximated, "mirrored layout"},
		{emf().add(emrSetTextJustification, int32(3), int32(1)).bytes(), warn.Approximated, "text justification"},
		{emf().add(emrWidenPath).bytes(), warn.Approximated, "path widening"},
		{emf().add(emrExtFloodFill, int32(0), int32(0), uint32(0), uint32(0)).bytes(), warn.Omitted, "flood fill"},
		{emf().add(emrGLSRecord, uint32(0)).bytes(), warn.Omitted, "OpenGL"},
		{emf().add(emrExtCreateFontIndirectW, uint32(1), font).add(emrSelectObject, uint32(1)).add(emrExtTextOutW, extTextOutW(10, 10, "A", nil)...).bytes(), warn.Approximated, "a font narrowed or widened"},
		{wmf().add(metaCreatePatternBrush, make([]byte, 40)).bytes(), warn.Approximated, "device-dependent bitmap"},
		{wmf().add(metaFloodFill, uint32(0), int16(0), int16(0)).bytes(), warn.Omitted, "flood fill"},
		{wmf().add(metaPolygon, int16(-1)).bytes(), warn.Omitted, "WMF polygon"},
		{wmf().add(metaCreateRegion, make([]byte, 10), uint16(2), make([]byte, 10)).bytes(), warn.Approximated, "several bands"},
	} {
		w := parseOK(t, tc.data).Warnings()
		if len(w) != 1 || w[0].Effect != tc.effect || !strings.Contains(w[0].Message, tc.want) {
			t.Errorf("warnings %v, want one %s of %q", w, tc.effect, tc.want)
		}
	}
}
