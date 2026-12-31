package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestStroke_PaintedLineInOneColorIsWarned checks that a gradient line whose
// arrowhead or bands leave it one color says so, and that a plain one does not.
func TestStroke_PaintedLineInOneColorIsWarned(t *testing.T) {
	t.Parallel()
	red := css.Color{R: 1, A: 1}
	paint := &Fill{Kind: FillGradient, Gradient: &Gradient{Stops: []Stop{{Color: red}, {Position: 1, Color: css.Color{B: 1, A: 1}}}}}
	for name, tc := range map[string]struct {
		line Line
		want int
	}{
		"plain":     {Line{}, 0},
		"arrowhead": {Line{Tail: Arrow{Kind: ArrowTriangle}}, 1},
		"bands":     {Line{Compound: shape.CompoundDouble}, 1},
	} {
		b := &builder{warned: map[string]bool{}}
		l := tc.line
		l.Width, l.Color, l.Paint = 4, red, paint
		if b.stroke(&l, typeset.RectOps(typeset.Rect{Width: 100, Height: 50})); len(b.warnings) != tc.want {
			t.Errorf("%s: warnings %+v, want %d", name, b.warnings, tc.want)
		}
	}
}
