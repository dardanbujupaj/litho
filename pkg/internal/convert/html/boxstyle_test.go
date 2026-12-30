package html

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestMarginBox_SharesTheStylesOfItsPages locks that the pages alike lay their
// page-margin boxes out with one copy of each style they derive, and that a
// document whose pages differ does not keep them all.
func TestMarginBox_SharesTheStylesOfItsPages(t *testing.T) {
	t.Parallel()
	s := &pageSetup{}
	of := css.Initial()
	k := boxStyle{of: of, kind: placedStyle, x: 1, y: 2, w: 3, h: 4}
	st := s.boxStyle(k)
	if again := s.boxStyle(k); again != st {
		t.Error("the same style twice")
	}
	if st.Width != css.Pts(3) || st.Height != css.Pts(4) || st.Left != css.Pts(1) || st.Top != css.Pts(2) || st.Position != css.Absolute {
		t.Errorf("placed: %+v by %+v at %+v, %+v", st.Width, st.Height, st.Left, st.Top)
	}
	if of.Position == css.Absolute {
		t.Error("the style of the box changed")
	}
	in := s.boxStyle(boxStyle{of: of, kind: contentStyle, y: 5, h: -1})
	if in.Position != css.Static || in.Margin[css.Top] != css.Pts(5) || in.Width.Kind != css.Auto || in.Height.Kind != css.Auto {
		t.Errorf("content: position %v, margin %+v, size %+v by %+v", in.Position, in.Margin, in.Width, in.Height)
	}
	for i := range 10 * maxBoxStyles {
		s.boxStyle(boxStyle{of: of, kind: probeStyle, w: float64(i), h: -1})
		if len(s.styles) > maxBoxStyles {
			t.Fatalf("%d styles kept, want at most %d", len(s.styles), maxBoxStyles)
		}
	}
}
