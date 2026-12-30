package metafile

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// hatched returns an EMF whose brush 1, a hatch, is selected.
func hatched() *emfBuilder {
	return newEMF(100, 100).
		add(emrCreateBrushIndirect, uint32(1), uint32(bsHatched), uint32(0x0000FF), uint32(4)).
		add(emrSelectObject, uint32(1))
}

// region returns the body of a RegionData object of the rectangles rects.
func region(rects ...[4]int32) []byte {
	b := le(uint32(32), uint32(1), uint32(len(rects)), uint32(16*len(rects)), int32(0), int32(0), int32(100), int32(100))
	for _, r := range rects {
		b = append(b, le(r[0], r[1], r[2], r[3])...)
	}
	return b
}

// TestParse_SharesThePatternOfABrush checks that the shapes one hatched brush
// paints share one fill.
func TestParse_SharesThePatternOfABrush(t *testing.T) {
	e := hatched()
	for i := range int32(3) {
		e.add(emrRectangle, i, i, i+50, i+50)
	}
	ps := paths(parseOK(t, e.bytes()).frags)
	if len(ps) != 3 || ps[0].Fill.Tiling == nil || ps[1].Fill != ps[0].Fill || ps[2].Fill != ps[0].Fill {
		t.Errorf("%d paths of the fills %p, %p, want one tiling for the three", len(ps), ps[0].Fill, ps[1].Fill)
	}
}

// TestParse_SharesARepeatedBitmap checks that records which draw the same
// part of the same bitmap share one picture, and that another raster operation
// makes its own.
func TestParse_SharesARepeatedBitmap(t *testing.T) {
	bmi, bits := checker()
	e := newEMF(100, 100)
	for i, rop := range []uint32{ropSrcCopy, ropSrcCopy, ropNotSrcCopy} {
		e.add(emrStretchDIBits, int32(0), int32(0), int32(0), int32(0), int32(20*i), int32(0), int32(0), int32(0), int32(2), int32(2),
			uint32(80), uint32(len(bmi)), uint32(80+len(bmi)), uint32(len(bits)), uint32(0), rop, int32(10), int32(10), bmi, bits)
	}
	var got []*typeset.ImageSource
	for _, f := range leaves(parseOK(t, e.bytes()).frags) {
		if img, ok := f.(*typeset.Image); ok {
			got = append(got, img.Source)
		}
	}
	if len(got) != 3 || got[0] != got[1] || got[1] == got[2] {
		t.Errorf("sources %p, want the first two alike and the inverted one apart", got)
	}
}

// TestParse_RegionKeepsTheFillsBeforeIt checks that a region painted with
// the brush of the shapes before it leaves their fill rule alone.
func TestParse_RegionKeepsTheFillsBeforeIt(t *testing.T) {
	rgn := region([4]int32{0, 0, 10, 10}, [4]int32{5, 5, 20, 20})
	e := newEMF(100, 100)
	e.add(emrRectangle, int32(0), int32(0), int32(50), int32(50))
	e.add(emrPaintRgn, int32(0), int32(0), int32(100), int32(100), uint32(len(rgn)), rgn)
	ps := paths(parseOK(t, e.bytes()).frags)
	if len(ps) != 2 || ps[0].Fill.Rule != typeset.EvenOdd || ps[1].Fill.Rule != typeset.NonZero {
		t.Errorf("fills %+v, want the rectangle's even-odd and the region's nonzero", ps)
	}
}

// TestParse_DrawsWhatADocumentAccepts checks records whose shapes a document
// would refuse as they stand: a clip to a region of no rectangle, points that
// start with the end of a figure, a pen of negative width.
func TestParse_DrawsWhatADocumentAccepts(t *testing.T) {
	empty := region()
	for name, e := range map[string]*emfBuilder{
		"clip": newEMF(100, 100).add(emrExtSelectClipRgn, uint32(len(empty)), uint32(1), empty).
			add(emrRectangle, int32(0), int32(0), int32(50), int32(50)),
		"points": newEMF(100, 100).add(emrPolyDraw, int32(0), int32(0), int32(0), int32(0), uint32(2), int32(5), int32(5), int32(9), int32(9), []byte{0x01, 0x02}),
		"pen": newEMF(100, 100).add(emrCreatePen, uint32(1), uint32(psGeometric), int32(-4), int32(0), uint32(0)).add(emrSelectObject, uint32(1)).
			add(emrRectangle, int32(0), int32(0), int32(50), int32(50)),
	} {
		pic := parseOK(t, e.bytes())
		if len(pic.frags) == 0 {
			t.Errorf("%s: nothing is drawn", name)
		}
		d := &typeset.Document{Pages: []*typeset.Page{{Width: 100, Height: 100, Content: pic.Draw(context.Background(), typeset.Rect{Width: 100, Height: 100})}}}
		if err := typeset.Write(context.Background(), d, io.Discard, typeset.Options{}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestParse_AngleArcEndsAfterItsTurns checks that an arc of more than one
// turn ends where its sweep does.
func TestParse_AngleArcEndsAfterItsTurns(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrMoveToEx, int32(60), int32(50))
	e.add(emrAngleArc, int32(50), int32(50), uint32(10), float32(0), float32(450))
	ps := paths(parseOK(t, e.bytes()).frags)
	if len(ps) != 1 {
		t.Fatalf("got %d paths, want 1", len(ps))
	}
	// A line a pixel wide runs through the centers of its pixels.
	if end := ps[0].Ops[len(ps[0].Ops)-1].P[2]; !near(end.X, 50.5) || !near(end.Y, 40.5) {
		t.Errorf("the arc ends at %v, want (50.5, 40.5)", end)
	}
}

// TestParse_LongDashArray checks that a pen of more lengths than GDI makes
// one of is solid, with a warning, and one of as many keeps them.
func TestParse_LongDashArray(t *testing.T) {
	for _, tc := range []struct{ entries, dashes, warnings int }{{16, 16, 0}, {17, 0, 1}} {
		e := newEMF(100, 100).
			add(emrExtCreatePen, uint32(1), uint32(0), uint32(0), uint32(0), uint32(0), uint32(psGeometric|psUserStyle), uint32(3), uint32(bsSolid), uint32(0), uint32(0), uint32(tc.entries), slices.Repeat(le(uint32(2)), tc.entries)).
			add(emrSelectObject, uint32(1)).
			add(emrLineTo, int32(50), int32(50))
		pic := parseOK(t, e.bytes())
		ps := paths(pic.frags)
		if len(ps) != 1 || len(ps[0].Stroke.Dash) != tc.dashes || len(pic.Warnings()) != tc.warnings {
			t.Errorf("%d entries: %d dashes and warnings %v, want %d and %d", tc.entries, len(ps[0].Stroke.Dash), pic.Warnings(), tc.dashes, tc.warnings)
		}
	}
}

// TestParse_SaysThatWarningsFollow checks that a picture of more distinct
// warnings than it records says so in its last.
func TestParse_SaysThatWarningsFollow(t *testing.T) {
	w := &wmfBuilder{bbox: [4]int16{0, 0, 100, 100}, inch: 72}
	for i := range uint32(2 * maxWarnings) {
		w.add(metaPatBlt, 0x00A00000+i, int16(10), int16(10), int16(0), int16(0))
	}
	got := parseOK(t, w.bytes()).Warnings()
	if len(got) != maxWarnings+1 || !strings.Contains(got[maxWarnings].Message, "more is left out") {
		t.Errorf("%d warnings, the last %v; want %d and one that more follow", len(got), got[len(got)-1], maxWarnings)
	}
}

// TestParse_ExcludedClipCoversTheFrame checks that what lies outside an
// excluded rectangle stays drawn to the corners of a frame of any size.
func TestParse_ExcludedClipCoversTheFrame(t *testing.T) {
	const side = 100_000_000
	e := newEMF(side, side)
	e.add(emrExcludeClipRect, int32(0), int32(0), int32(5), int32(5))
	e.add(emrRectangle, int32(0), int32(0), int32(side), int32(side))
	g, ok := parseOK(t, e.bytes()).frags[0].(*typeset.Group)
	if !ok || opsBox(g.Clip.Ops).x1 < side {
		t.Errorf("clip %+v, want one past %d", g, side)
	}
}

// TestByteRun_HalfWidthKatakana checks that a Shift JIS katakana of one byte
// leaves the character after it alone, and that a lead byte takes its pair.
func TestByteRun_HalfWidthKatakana(t *testing.T) {
	for in, want := range map[string]string{"\xb1A": "ｱA", "\x82\xa0A": "あA", "\xdfB": "ﾟB"} {
		if got := string(byteRun([]byte(in), 128, nil).runes); got != want {
			t.Errorf("byteRun(% x) = %q, want %q", in, got, want)
		}
	}
}

// ending is a context canceled after it was asked left times.
type ending struct {
	context.Context
	left int
}

func (c *ending) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// TestParse_LooksAtTheContextWithinARecord checks that the items of one long
// record are not all played once the context has ended.
func TestParse_LooksAtTheContextWithinARecord(t *testing.T) {
	const n = 5000
	rects := make([][4]int32, n)
	rgn := region(rects...)
	poly := newEMF(100, 100).add(emrPolyPolygon, int32(0), int32(0), int32(0), int32(0), uint32(n), uint32(3*n),
		slices.Repeat(le(uint32(3)), n), make([]byte, 24*n))
	paint := newEMF(100, 100).add(emrPaintRgn, int32(0), int32(0), int32(100), int32(100), uint32(len(rgn)), rgn)
	gradient := newEMF(100, 100).add(emrGradientFill, int32(0), int32(0), int32(0), int32(0), uint32(3), uint32(n), uint32(2),
		make([]byte, 48), slices.Repeat(le(uint32(0), uint32(1), uint32(2)), n))
	for name, e := range map[string]*emfBuilder{"polygons": poly, "region": paint, "gradient": gradient} {
		ctx := &ending{Context: context.Background(), left: 3}
		if _, err := Parse(ctx, e.bytes(), Options{}); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v, want the context's error", name, err)
		}
	}
}

// TestParse_KeepsPalettesInTheFile checks that a palette holds no copy of its
// record: 16 of the most entries a record states cost less than their bytes.
func TestParse_KeepsPalettesInTheFile(t *testing.T) {
	const entries = 1<<16 - 1
	e := newEMF(100, 100)
	for i := range uint32(16) {
		e.add(emrCreatePalette, i+1, uint16(0x300), uint16(entries), make([]byte, 4*entries))
	}
	data := e.bytes()
	got := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			parsePalettes(b, data)
		}
	}).AllocedBytesPerOp()
	if got > int64(len(data)) {
		t.Errorf("%d bytes allocated for %d of records", got, len(data))
	}
}

func parsePalettes(b *testing.B, data []byte) {
	if _, err := Parse(context.Background(), data, Options{}); err != nil {
		b.Fatal(err)
	}
}
