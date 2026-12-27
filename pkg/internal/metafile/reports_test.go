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

// TestParse_SkipsMalformedText checks that a text record whose string is
// not there is left out with a warning, and the records after it drawn.
func TestParse_SkipsMalformedText(t *testing.T) {
	bad := extTextOutW(0, 0, "AB", nil)
	bad[10] = uint32(1 << 20) // the string's offset
	small := []any{int32(0), int32(0), uint32(100), uint32(0x100), uint32(1), float32(1), float32(1)}
	w := &wmfBuilder{bbox: [4]int16{0, 0, 100, 100}, inch: 72}
	w.add(metaExtTextOut, int16(0), int16(0), int16(100), uint16(0), []byte("AB")).
		add(metaTextOut, int16(100), []byte("AB")).
		add(metaRectangle, int16(50), int16(50), int16(0), int16(0))
	rect := []any{int32(0), int32(0), int32(50), int32(50)}
	for name, data := range map[string][]byte{
		"ext":   newEMF(100, 100).add(emrExtTextOutW, bad...).add(emrRectangle, rect...).bytes(),
		"small": newEMF(100, 100).add(emrSmallTextOut, small...).add(emrRectangle, rect...).bytes(),
		"wmf":   w.bytes(),
	} {
		pic := parseOK(t, data)
		if n := len(paths(pic.frags)); n != 1 {
			t.Errorf("%s: %d paths drawn, want the rectangle after the text", name, n)
		}
		if w := pic.Warnings(); len(w) != 1 || w[0].Code != warn.PictureUnreadable || w[0].Effect != warn.Omitted {
			t.Errorf("%s: warnings %v, want one of the text", name, w)
		}
	}
}

// TestParse_WMFTextCountLowByte checks that the count of a META_EXTTEXTOUT
// record is read from its low byte when it is negative.
func TestParse_WMFTextCountLowByte(t *testing.T) {
	w := &wmfBuilder{bbox: [4]int16{0, 0, 100, 100}, inch: 72}
	w.add(metaExtTextOut, int16(50), int16(10), uint16(0xFE02), uint16(0), []byte("AB"), int16(20), int16(20))
	pic := parseOK(t, w.bytes())
	ts := texts(pic.frags)
	if len(ts) != 1 || len(ts[0].Glyphs) != 2 {
		t.Fatalf("texts %v, want one of two glyphs", ts)
	}
	if w := pic.Warnings(); len(w) != 0 {
		t.Errorf("warnings %v", w)
	}
}

// TestParse_PaletteColours checks that a colour given as a palette index
// is the selected palette's, and black with a warning past it.
func TestParse_PaletteColours(t *testing.T) {
	pal := []any{uint16(0x300), uint16(2), uint32(0x0000FF), uint32(0x00FF00)}
	fills := func(brushes ...uint32) []byte {
		e := newEMF(100, 100).add(emrCreatePalette, append([]any{uint32(1)}, pal...)...).add(emrSelectPalette, uint32(1))
		for i, c := range brushes {
			e.add(emrCreateBrushIndirect, uint32(2+i), uint32(bsSolid), c, uint32(0)).add(emrSelectObject, uint32(2+i)).
				add(emrRectangle, int32(0), int32(0), int32(50), int32(50))
		}
		return e.bytes()
	}
	w := &wmfBuilder{bbox: [4]int16{0, 0, 100, 100}, inch: 72}
	w.add(metaCreatePalette, pal...).add(metaSelectPalette, uint16(0)).
		add(metaCreateBrushIndirect, uint16(bsSolid), uint32(0x01000001), uint16(0)).add(metaSelectObject, uint16(1)).
		add(metaRectangle, int16(50), int16(50), int16(0), int16(0))
	red, green := typeset.Color{R: 1, A: 1}, typeset.Color{G: 1, A: 1}
	for _, tc := range []struct {
		name  string
		data  []byte
		want  []typeset.Color
		warns int
	}{
		{"emf", fills(0x01000000, 0x01000001), []typeset.Color{red, green}, 0},
		{"emf, past the palette", fills(0x01000002), []typeset.Color{typeset.Black}, 1},
		{"wmf", w.bytes(), []typeset.Color{green}, 0},
	} {
		pic := parseOK(t, tc.data)
		var got []typeset.Color
		for _, p := range paths(pic.frags) {
			got = append(got, p.Fill.Color)
		}
		if len(got) != len(tc.want) || len(pic.Warnings()) != tc.warns {
			t.Fatalf("%s: colours %v and warnings %v", tc.name, got, pic.Warnings())
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: colour %d = %v, want %v", tc.name, i, got[i], tc.want[i])
			}
		}
	}
}

// TestParse_HatchedPen checks that a hatched pen paints its hatch where its
// stroke would paint, for a line and for the outline of a filled shape.
func TestParse_HatchedPen(t *testing.T) {
	e := newEMF(100, 100).
		add(emrExtCreatePen, uint32(1), uint32(0), uint32(0), uint32(0), uint32(0), uint32(psGeometric), uint32(10), uint32(bsHatched), uint32(0x0000FF), uint32(1), uint32(0)).
		add(emrSelectObject, uint32(1)).
		add(emrMoveToEx, int32(20), int32(50)).add(emrLineTo, int32(80), int32(50)).
		add(emrRectangle, int32(20), int32(20), int32(80), int32(80))
	pic := parseOK(t, e.bytes())
	var hatched []*typeset.Group
	for _, f := range pic.frags {
		if g, ok := f.(*typeset.Group); ok && g.Transparency != nil {
			hatched = append(hatched, g)
		}
	}
	if len(hatched) != 2 {
		t.Fatalf("fragments %v, want two hatched strokes", pic.frags)
	}
	for i, want := range []box{{0, 30, 100, 70}, {-30, -30, 130, 130}} {
		mask, ok := hatched[i].Transparency.Mask.Content[0].(*typeset.Path)
		if !ok || mask.Fill != nil || mask.Stroke == nil || mask.Stroke.Width != 10 {
			t.Errorf("stroke %d: mask %+v, want a stroke 10 wide", i, mask)
		}
		area := hatched[i].Content[0].(*typeset.Path)
		b := bounds(area)
		if area.Fill.Tiling == nil || b.x0 > want.x0+20 || b.x1 < want.x1-20 || b.y0 > want.y0+20 || b.y1 < want.y1-20 {
			t.Errorf("stroke %d: hatch over %v", i, b)
		}
	}
	if n := len(paths(pic.frags)); n != 3 {
		t.Errorf("%d paths, want the two hatches and the rectangle's fill", n)
	}
	if w := pic.Warnings(); len(w) != 0 {
		t.Errorf("warnings %v", w)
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
	pen := func(style uint32) *emfBuilder {
		return emf().add(emrExtCreatePen, uint32(1), uint32(0), uint32(0), uint32(0), uint32(0), uint32(psGeometric), uint32(3), style, uint32(0), uint32(0), uint32(0))
	}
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
		{pen(bsPattern).bytes(), warn.Approximated, "a pen of a bitmap pattern"},
		{clipped().add(emrExcludeClipRect, rect...).bytes(), warn.Approximated, "a clip of several shapes"},
		{clipped().add(emrOffsetClipRgn, int32(1), int32(1)).bytes(), warn.Approximated, "clip offset"},
		{clipped().add(emrSetMetaRgn).bytes(), warn.Approximated, "meta-region"},
		{emf().add(emrSetLayout, uint32(1)).bytes(), warn.Approximated, "mirrored layout"},
		{emf().add(emrSetTextJustification, int32(3), int32(1)).bytes(), warn.Approximated, "text justification"},
		{emf().add(emrWidenPath).bytes(), warn.Approximated, "path widening"},
		{emf().add(emrExtFloodFill, int32(0), int32(0), uint32(0), uint32(0)).bytes(), warn.Omitted, "flood fill"},
		{emf().add(emrGLSRecord, uint32(0)).bytes(), warn.Omitted, "OpenGL"},
		{emf().add(emrResizePalette, uint32(1), uint32(2)).bytes(), warn.Approximated, "palette change"},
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
