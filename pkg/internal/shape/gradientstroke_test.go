package shape

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestGradientStroke_ArrowheadsAndBands checks that a gradient paints a line's
// arrowheads and each band of a compound line beside the line itself, by the
// rule each fills by.
func TestGradientStroke_ArrowheadsAndBands(t *testing.T) {
	t.Parallel()
	ops := []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 0, Y: 10}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 100, Y: 10}}}}
	stops := []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 1}}, {Offset: 1, Color: typeset.Color{B: 1, A: 1}}}
	for name, tc := range map[string]struct {
		line Line
		want int
		rule typeset.FillRule
	}{
		"plain":        {Line{Width: 4}, 1, typeset.NonZero},
		"arrowheads":   {Line{Width: 4, Head: Arrowhead{Kind: ArrowTriangle}, Tail: Arrowhead{Kind: ArrowOval}}, 3, typeset.NonZero},
		"bands":        {Line{Width: 4, Compound: CompoundTriple}, 3, typeset.EvenOdd},
		"dashed bands": {Line{Width: 4, Compound: CompoundDouble, Dash: []float64{4, 4}, DashBands: true}, 2, typeset.NonZero},
	} {
		frags := GradientStroke(nil, ops, tc.line, Paint{Kind: PaintGradient, Stops: stops}, typeset.Rect{Width: 100, Height: 20})
		if len(frags) != tc.want {
			t.Errorf("%s: %d fragments, want %d", name, len(frags), tc.want)
		}
		for _, f := range frags {
			if p := f.(*typeset.Path); p.Fill == nil || p.Fill.Shading == nil || p.Stroke != nil {
				t.Errorf("%s: %+v is not filled with the gradient", name, p)
			}
		}
		if len(frags) > 0 && frags[0].(*typeset.Path).Fill.Rule != tc.rule {
			t.Errorf("%s: rule %v, want %v", name, frags[0].(*typeset.Path).Fill.Rule, tc.rule)
		}
	}
}
