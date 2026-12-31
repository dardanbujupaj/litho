package shape

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// LargerTiles warns of a tiled picture fill that [TileSize] grew.
const LargerTiles = "a tiled picture fill needs too many copies and is drawn in larger tiles"

// TileSize returns the size at which tiles of w by h points, both positive
// and finite, repeat over the finite area in at most [MaxTileCells] cells: w
// by h, or, with grown set, both doubled as often as it takes. Tiles that small
// show no texture at any size, so larger ones keep the colors of the area.
func TileSize(area typeset.Rect, w, h float64) (tw, th float64, grown bool) {
	for tilesOver(area, w, h) > MaxTileCells {
		w, h, grown = 2*w, 2*h, true
	}
	return w, h, grown
}

// tilesOver returns the tiles of w by h points that cover area.
func tilesOver(area typeset.Rect, w, h float64) float64 {
	return math.Ceil(area.Width/w) * math.Ceil(area.Height/h)
}
