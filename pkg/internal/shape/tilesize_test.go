package shape

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestTileSize checks that tiles that fit keep their size, and that smaller
// ones are doubled until they fit, no more.
func TestTileSize(t *testing.T) {
	area := typeset.Rect{X: 5, Width: 1024, Height: 1024}
	for _, tc := range []struct {
		w, h, tw, th float64
		grown        bool
	}{
		{1, 1, 1, 1, false},
		{8, 0.125, 8, 0.125, false},
		{0.5, 1, 1, 2, true},
		{0.25, 0.25, 1, 1, true},
		{math.SmallestNonzeroFloat64, 2000, 0, 0, true},
	} {
		w, h, grown := TileSize(area, tc.w, tc.h)
		if tc.tw > 0 && (w != tc.tw || h != tc.th) || grown != tc.grown {
			t.Errorf("tiles of %g by %g repeat at %g by %g, grown %v, want %g by %g, %v", tc.w, tc.h, w, h, grown, tc.tw, tc.th, tc.grown)
		}
		if cells := math.Ceil(area.Width/w) * math.Ceil(area.Height/h); !(cells <= MaxTileCells) {
			t.Errorf("tiles of %g by %g repeat in %g cells", tc.w, tc.h, cells)
		}
	}
}
