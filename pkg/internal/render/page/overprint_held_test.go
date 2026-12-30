package page

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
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
