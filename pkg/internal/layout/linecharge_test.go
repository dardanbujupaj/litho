package layout

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// clearLeft moves a box below the left floats before it.
func clearLeft(s *css.Style) { s.Clear = css.ClearLeft }

// TestLines_LaidOutAgainAreChargedOnce holds what the engine is charged for a
// box laid out beside one float after the other to what one layout of it is.
func TestLines_LaidOutAgainAreChargedOnce(t *testing.T) {
	held := func(pairs int) int64 {
		var kids []*Node
		for range pairs {
			kids = append(kids, el(sty(float(css.FloatLeft), clearLeft, width(20), height(5))))
			kids = append(kids, el(sty(float(css.FloatLeft), clearLeft, width(80), height(5))))
		}
		box := el(sty(width(50), func(s *css.Style) { s.Overflow = css.OverflowHidden }), txt(inlineSty(), strings.Repeat("a b ", 2000)))
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
		defer done()
		pb := page(100, 60000)
		if _, _, err := layoutFlow(limits.WithLayoutRuns(ctx), doc(append(kids, box)...), ahem(t), Options{Page: pb}, pb, nil, nil, css.HorizontalTB); err != nil {
			t.Fatal(err)
		}
		return mem.Held()
	}
	if once, often := held(1), held(10); often > once+once/2 {
		t.Errorf("%d bytes charged for a box laid out beside 20 floats, %d beside 2", often, once)
	}
}
