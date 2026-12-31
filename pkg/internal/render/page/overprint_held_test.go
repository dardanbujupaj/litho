package page

import (
	"image"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/blend"
	"github.com/gotenberg/litho/pkg/models"
)

// TestSpotPlanesHeld pins that the spot colorant planes of a page count in the
// memory the process shares while the page is drawn, and are given back with it.
func TestSpotPlanesHeld(t *testing.T) {
	t.Parallel()
	f := overprintFixture("/Sp cs 1 scn 0 0 100 100 re f")
	doc, pg := open(t, f.bytes(), models.Limits{})
	pool := limits.NewPool(math.MaxInt64, 1, nil)
	opts := f.options()
	for _, overprint := range []bool{false, true} {
		opts.Overprint = overprint
		before := pool.Peak()
		if _, _, err := Render(limits.ContextWithPool(t.Context(), pool), doc, pg, opts); err != nil {
			t.Fatal(err)
		}
		want := int64(0)
		if overprint {
			want = 100 * 100 * spotPixelBytes
		}
		if got := pool.Peak() - before; got != want || pool.Stats().Held != 0 {
			t.Errorf("overprint %v: %d bytes held at most and %d after, want %d and 0", overprint, got, pool.Stats().Held, want)
		}
	}
}

// TestSpotPlanesRefusedHoldNothing pins that planes a group refuses give their
// memory back at once: every spot colour of the page asks for them again. No
// document gets there, since the page group, of the same size, passed the budget
// before.
func TestSpotPlanesRefusedHoldNothing(t *testing.T) {
	t.Parallel()
	g, err := blend.NewGroup(image.Rect(0, 0, 10, 10), blend.Backdrop{}, blend.Attributes{Isolated: true, Space: blend.NewSpace(blend.CMYK, "DeviceCMYK", nil)}, 100)
	if err != nil {
		t.Fatal(err)
	}
	pool := limits.NewPool(math.MaxInt64, 1, nil)
	r := &renderer{ctx: limits.ContextWithPool(t.Context(), pool), budget: 99}
	for range 2 {
		if err := r.enableSpots(g); err == nil {
			t.Fatal("planes of 100 pixels fit a budget of 99")
		}
	}
	if held := pool.Stats().Held; held != 0 || pool.Peak() != 100*spotPixelBytes {
		t.Errorf("%d bytes held after the refusals, %d at most, want 0 and %d", held, pool.Peak(), 100*spotPixelBytes)
	}
}
