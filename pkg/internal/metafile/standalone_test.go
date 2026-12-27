package metafile

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// bareWMF returns a WMF without a placeable record that sets the window
// from (ox, oy) of extent (ex, ey) and draws a rectangle from (x0, y0) to
// (x1, y1).
func bareWMF(ox, oy, ex, ey, x0, y0, x1, y1 int16) []byte {
	w := &wmfBuilder{}
	w.add(metaSetMapMode, uint16(mmAnisotropic)).add(metaSetWindowOrg, oy, ox).add(metaSetWindowExt, ey, ex)
	w.add(metaCreateBrushIndirect, uint16(bsSolid), uint32(0x0000FF), uint16(0)).add(metaSelectObject, uint16(0))
	w.add(metaRectangle, y1, x1, y0, x0)
	return w.bytes()[placeableSize:]
}

// TestParse_SizesAWMFThatStatesNoSize checks the size of a WMF without a
// placeable record: in a document its units are twips; standalone they are
// pixels of a 96th of an inch, scaled down to ten inches past them. In
// both, a window of negative extent is the box it covers, drawn the right
// way up, and one of a single unit gives way to what is drawn.
func TestParse_SizesAWMFThatStatesNoSize(t *testing.T) {
	for _, tc := range []struct {
		name       string
		data       []byte
		standalone bool
		w, h       float64
		// at is where the rectangle lies on a drawing of w by h points.
		at box
	}{
		{"in a document", bareWMF(0, 0, 200, 100, 20, 10, 60, 30), false, 10, 5, box{1, 0.5, 3, 1.5}},
		{"in a document, upward", bareWMF(0, 100, 200, -100, 20, 90, 60, 70), false, 10, 5, box{1, 0.5, 3, 1.5}},
		{"in a document, up and leftward", bareWMF(200, 100, -200, -100, 180, 90, 140, 70), false, 10, 5, box{1, 0.5, 3, 1.5}},
		{"in a document, one unit", bareWMF(0, 0, 1, 1, 100, 100, 300, 200), false, 10, 5, box{0, 0, 10, 5}},
		{"pixels", bareWMF(0, 0, 200, 100, 20, 10, 60, 30), true, 150, 75, box{15, 7.5, 45, 22.5}},
		{"past ten inches", bareWMF(0, 0, 7200, 3600, 0, 0, 720, 720), true, 720, 360, box{0, 0, 72, 72}},
		{"upward", bareWMF(0, 100, 200, -100, 20, 90, 60, 70), true, 150, 75, box{15, 7.5, 45, 22.5}},
		{"one unit", bareWMF(0, 0, 1, 1, 100, 100, 300, 200), true, 150, 75, box{0, 0, 150, 75}},
	} {
		pic, err := Parse(t.Context(), tc.data, Options{Standalone: tc.standalone})
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if !near(pic.Width, tc.w) || !near(pic.Height, tc.h) {
			t.Errorf("%s: %v by %v points, want %v by %v", tc.name, pic.Width, pic.Height, tc.w, tc.h)
		}
		g, ok := pic.Draw(context.Background(), typeset.Rect{Width: tc.w, Height: tc.h})[0].(*typeset.Group)
		if !ok {
			t.Fatalf("%s: the drawing is no group", tc.name)
		}
		b := bounds(paths(g.Content)[0])
		p, q := apply(g.Transform, pt{X: b.x0, Y: b.y0}), apply(g.Transform, pt{X: b.x1, Y: b.y1})
		if got := (box{p.X, p.Y, q.X, q.Y}).norm(); !nearBox(got, tc.at) {
			t.Errorf("%s: the rectangle lies at %+v, want %+v", tc.name, got, tc.at)
		}
	}
}

// withDescription returns the EMF data, its header of 88 bytes grown by
// the description s and stating n UTF-16 units of it ([MS-EMF] 2.3.4.2).
func withDescription(data []byte, s string, n uint32) []byte {
	d := utf16le(s)
	for len(d)%4 != 0 {
		d = append(d, 0)
	}
	out := slices.Concat(data[:88], d, data[88:])
	copy(out[4:], le(uint32(88+len(d))))
	copy(out[60:], le(n, uint32(88)))
	return out
}

// TestParse_ReadsTheTitleOfAnEMF checks the picture's title: the second
// string of the header's description, nothing when it names the program
// alone or states more units than the header holds.
func TestParse_ReadsTheTitleOfAnEMF(t *testing.T) {
	e := newEMF(10, 10).add(emrRectangle, int32(0), int32(0), int32(10), int32(10)).bytes()
	for _, tc := range []struct {
		description string
		n           uint32
		want        string
	}{
		{"Program\x00A \n title\x00\x00", 19, "A title"},
		{"Program\x00\x00", 9, ""},
		{"Program", 7, ""},
		{"Program\x00Title\x00\x00", 1 << 31, ""},
		{"", 0, ""},
		{"P\x00" + strings.Repeat("x", maxTitleChars), maxTitleChars + 2, strings.Repeat("x", maxTitleChars-2)},
	} {
		if got := parseOK(t, withDescription(e, tc.description, tc.n)).Title; got != tc.want {
			t.Errorf("%q: title %q, want %q", tc.description, got, tc.want)
		}
	}
}

// TestParse_ReportsWhatEMFPlusRecordsHoldAlone checks the warning of each
// kind of EMF+ file ([MS-EMFPLUS] 2.3.3.3): none for a dual one, whose EMF
// records carry the picture, one for a file whose EMF records do not
// repeat the others, and one for a file of EMF+ records alone.
func TestParse_ReportsWhatEMFPlusRecordsHoldAlone(t *testing.T) {
	plus := func(flags uint16) *emfBuilder {
		return newEMF(10, 10).add(emrComment, uint32(16), uint32(emfPlusSignature), uint16(emfPlusHeader), flags, uint32(12), uint32(0))
	}
	rect := []any{int32(0), int32(0), int32(5), int32(5)}
	for _, tc := range []struct {
		name string
		e    *emfBuilder
		want bool
	}{
		{"dual", plus(1).add(emrRectangle, rect...), false},
		{"not dual", plus(0).add(emrRectangle, rect...), true},
		{"alone", plus(1), true},
	} {
		w := parseOK(t, tc.e.bytes()).Warnings()
		if got := len(w) == 1 && w[0].Code == warn.PictureFormatUnsupported; got != tc.want || len(w) > 1 {
			t.Errorf("%s: warnings %v, want one %t", tc.name, w, tc.want)
		}
	}
}
