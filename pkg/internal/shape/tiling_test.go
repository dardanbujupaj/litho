package shape

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestFill_TilesFinePatternsOverLargeBoxes checks that the finest line
// patterns stay lines over a poster and over a banner, in a pattern of no more
// cells than a reader paints.
func TestFill_TilesFinePatternsOverLargeBoxes(t *testing.T) {
	for _, box := range []typeset.Rect{{X: 10, Y: 20, Width: 1684, Height: 2384}, {Width: 30000, Height: 9000}} {
		for name, lp := range linePatterns {
			if !manyPatternLines(box, lp) {
				continue
			}
			got := Fill(typeset.RectOps(box), box, Paint{Kind: PaintPattern, Pattern: name, Color: typeset.Color{A: 1}})
			p, ok := got[0].(*typeset.Path)
			if len(got) != 1 || !ok || p.Fill.Tiling == nil {
				t.Errorf("%s over %v: %#v, want one tiled path", name, box, got[0])
				continue
			}
			tl := p.Fill.Tiling
			if n := typeset.TilingCells(tl, box.Width, box.Height); n > MaxTileCells || PatternBlended(name, box) {
				t.Errorf("%s over %v: %g cells, blended %t", name, box, n, PatternBlended(name, box))
			}
			// The cell repeats its lines and their dashes without a seam.
			for _, period := range []float64{lp.pitch * patternPixel, 8 * patternPixel} {
				if n := tl.Width / period; n != math.Round(n) && (period != 8*patternPixel || lp.dash) {
					t.Errorf("%s: a cell of %g points, no multiple of %g", name, tl.Width, period)
				}
			}
		}
	}
}

// TestFill_NeverStretchesATiledPicture checks that a picture tiled in more
// cells than a reader paints is tiled larger, not stretched over the box.
func TestFill_NeverStretchesATiledPicture(t *testing.T) {
	box := typeset.Rect{Width: 5000, Height: 5000}
	got := Fill(typeset.RectOps(box), box, Paint{Kind: PaintPicture, Picture: &typeset.ImageSource{}, TileWidth: 1, TileHeight: 2})
	p, ok := got[0].(*typeset.Group).Content[0].(*typeset.Path)
	if !ok || p.Fill.Tiling == nil || p.Fill.Tiling.Width != 4 || p.Fill.Tiling.Height != 8 {
		t.Errorf("%#v, want tiles of 4 by 8 points", got[0])
	}
}
