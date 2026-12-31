package ooxml

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestShapeStyle_LargerTiles checks that a fill of more tiles than one may
// repeat is reported, a raster and a vector one alike, and no other.
func TestShapeStyle_LargerTiles(t *testing.T) {
	t.Parallel()
	area := typeset.Rect{Width: 500, Height: 500}
	raster := BlipFill{Tile: true, ScaleX: 1, ScaleY: 1, Width: 0.1, Height: 0.1, Picture: &typeset.ImageSource{Width: 1, Height: 1}}
	vector := raster
	vector.Picture, vector.Draw = nil, func(typeset.Rect) []typeset.Fragment { return nil }
	fits, stretched, unread := raster, raster, raster
	fits.ScaleX, fits.ScaleY = 10, 10
	stretched.Tile = false
	unread.Picture = nil
	for name, tc := range map[string]struct {
		blip *BlipFill
		want bool
	}{"raster": {&raster, true}, "vector": {&vector, true}, "fits": {&fits, false}, "stretched": {&stretched, false}, "without a picture": {&unread, false}, "no picture fill": {nil, false}} {
		if got := (ShapeStyle{Blip: tc.blip}).LargerTiles(area); got != tc.want {
			t.Errorf("%s: larger tiles %v, want %v", name, got, tc.want)
		}
	}
}
