package officefx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestWarpText_StopsReadingOutlinesAtItsCap checks that a run is no longer
// read once the operations of the warp are past [MaxWarpOps]: the outlines
// of a whole run could hold far more than the warp keeps.
func TestWarpText_StopsReadingOutlinesAtItsCap(t *testing.T) {
	const glyphs = 1000
	run := twoGlyphs(10)
	for i := range glyphs {
		run.AddGlyph(1, float64(i), 0, "a")
	}
	lanes := lanesOf(typeset.Rect{Width: 100, Height: 50}, "t", "b")
	allocs := testing.AllocsPerRun(5, func() {
		wp := &warper{ops: MaxWarpOps, outlines: &text.Outlines{}}
		wp.lanes = []laneText{{lane: &lanes[0], ink: true, box: typeset.Rect{Width: 1, Height: 1}}}
		wp.text(&warpRun{t: run, m: typeset.Identity})
		if !wp.capped {
			t.Fatal("the warp is not capped")
		}
	})
	if allocs > glyphs/2 {
		t.Errorf("%v allocations for a run of %d glyphs past the cap, want the reading to stop", allocs, glyphs)
	}
}
