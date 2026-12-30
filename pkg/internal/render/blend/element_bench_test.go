package blend

import (
	"context"
	"image"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// benchElements returns a full-page coverage, a full-page raster of short
// runs of one colour, and a full-page soft mask.
func benchElements() ([]float32, *surface.Canvas, *Mask) {
	const n = benchSide * benchSide
	cov := make([]float32, n)
	src := &surface.Canvas{Width: benchSide, Height: benchSide, Pix: make([]float32, 4*n)}
	mask := &surface.Mask{Width: benchSide, Height: benchSide, A: make([]float32, n)}
	for i := range n {
		cov[i], mask.A[i] = 1, 0.7
		v := float32((i/7)%100) / 200
		copy(src.Pix[4*i:], []float32{v, v / 2, v / 3, 1})
	}
	return cov, src, NewMask(mask, image.Point{}, 0)
}

// BenchmarkElement measures compositing a full-page element into an isolated
// sRGB group: one colour's coverage, and a raster, each with a soft mask and
// without.
func BenchmarkElement(b *testing.B) {
	ctx := context.Background()
	cov, src, mask := benchElements()
	for _, bc := range []struct {
		name string
		mask *Mask
	}{{"plain", nil}, {"masked", mask}} {
		params := Params{Mode: Multiply, SoftMask: bc.mask}
		b.Run("coverage/"+bc.name, func(b *testing.B) {
			g := benchGroup(b, Attributes{Isolated: true})
			b.ReportAllocs()
			for b.Loop() {
				if err := g.PaintCoverage(ctx, g.Bounds(), cov, Components{0.2, 0.4, 0.9}, params); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("canvas/"+bc.name, func(b *testing.B) {
			g := benchGroup(b, Attributes{Isolated: true})
			b.ReportAllocs()
			for b.Loop() {
				if err := g.PaintCanvas(ctx, src, image.Point{}, params); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkAlphaMask measures deriving a full-page alpha mask.
func BenchmarkAlphaMask(b *testing.B) {
	ctx := context.Background()
	_, src, _ := benchElements()
	g := benchGroup(b, Attributes{Isolated: true})
	if err := g.PaintCanvas(ctx, src, image.Point{}, Params{}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := AlphaMask(ctx, g, nil, benchSide*benchSide); err != nil {
			b.Fatal(err)
		}
	}
}
