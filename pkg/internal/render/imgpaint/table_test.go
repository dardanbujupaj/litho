package imgpaint

import (
	"context"
	"image"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// TestDrawTabledColumns draws upright images whole, where the taps of the
// columns come from a table, and one row at a time, where each pixel finds its
// own, and checks that both paint the same bits. The last drawing is wider than
// a table goes.
func TestDrawTabledColumns(t *testing.T) {
	ctx := context.Background()
	img := image.NewRGBA(image.Rect(0, 0, 37, 23))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 31)
	}
	plane := func(w, h int, interpolate bool) *Alpha {
		a := &Alpha{Width: w, Height: h, A: make([]uint8, w*h), Interpolate: interpolate}
		for i := range a.A {
			a.A[i] = uint8(i * 53)
		}
		return a
	}
	for _, tc := range []struct {
		name        string
		w, h        int
		m           geom.Matrix
		masks       Masks
		interpolate bool
		clip        bool
	}{
		{name: "nearest", w: 90, h: 60, m: geom.Matrix{80.3, 0, 0, 50.7, 3.4, 5.2}},
		{name: "interpolated and clipped", w: 90, h: 60, m: geom.Matrix{80.3, 0, 0, 50.7, 3.4, 5.2}, interpolate: true, clip: true},
		{name: "flipped both ways", w: 90, h: 60, m: geom.Matrix{-80.3, 0, 0, -50.7, 85.1, 57.9}, interpolate: true},
		{name: "reduced", w: 30, h: 20, m: geom.Matrix{17.3, 0, 0, 15.9, 1.4, 2.2}},
		{name: "reduced past the taps", w: 30, h: 20, m: geom.Matrix{2.3, 0, 0, 2.1, 1.4, 2.2}, masks: Masks{Mask: plane(37, 23, false), SMask: plane(200, 7, true)}},
		{name: "own-grid mask", w: 90, h: 60, m: geom.Matrix{80.3, 0, 0, 50.7, 3.4, 5.2}, masks: Masks{Mask: plane(37, 23, false), SMask: plane(200, 7, true)}},
		{name: "matte", w: 90, h: 60, m: geom.Matrix{80.3, 0, 0, 50.7, 3.4, 5.2}, masks: Masks{SMask: plane(37, 23, false), Matte: []float32{0.2, 0.5, 0.9}}},
		{name: "wider than the table", w: maxTabledColumns + 9, h: 3, m: geom.Matrix{maxTabledColumns + 7.5, 0, 0, 2.8, 0.7, 0.1}, interpolate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Params{Matrix: tc.m, Interpolate: tc.interpolate, Opacity: surface.NewOpacity(0.7)}
			row := p
			whole := newCanvas(t, tc.w, tc.h)
			if tc.clip {
				p.ClipRect = image.Rect(4, 3, tc.w-5, tc.h-2)
				p.Clip = &surface.Mask{Width: p.ClipRect.Dx(), Height: p.ClipRect.Dy(), A: make([]float32, p.ClipRect.Dx()*p.ClipRect.Dy())}
				for i := range p.Clip.A {
					p.Clip.A[i] = float32(i%5) / 4
				}
			}
			if err := Draw(ctx, whole, img, tc.masks, p); err != nil {
				t.Fatal(err)
			}
			painted := false
			for y := range tc.h {
				one := newCanvas(t, tc.w, 1)
				row.Origin = image.Pt(0, y)
				if tc.clip {
					if y < p.ClipRect.Min.Y || y >= p.ClipRect.Max.Y {
						continue
					}
					w := p.Clip.Width
					row.ClipRect = image.Rect(p.ClipRect.Min.X, 0, p.ClipRect.Max.X, 1)
					row.Clip = &surface.Mask{Width: w, Height: 1, A: p.Clip.A[(y-p.ClipRect.Min.Y)*w:][:w]}
				}
				if err := Draw(ctx, one, img, tc.masks, row); err != nil {
					t.Fatal(err)
				}
				for i, want := range one.Pix {
					got := whole.Pix[4*tc.w*y+i]
					painted = painted || got != 0
					if math.Float32bits(got) != math.Float32bits(want) {
						t.Fatalf("row %d, value %d: %v whole, %v a row at a time", y, i, got, want)
					}
				}
			}
			if !painted {
				t.Error("nothing was painted")
			}
		})
	}
}
