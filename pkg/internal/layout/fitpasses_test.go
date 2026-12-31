package layout

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestFloats_LineDescendsPastEveryNarrowGap sets a line whose words get
// taller the more of them fit beside floats that leave wider and wider gaps,
// each too short for the line it lets in: the line goes down to the last,
// which has nothing below it.
func TestFloats_LineDescendsPastEveryNarrowGap(t *testing.T) {
	const gaps = 80
	var kids []*Node
	last := 0.0
	for i := range gaps {
		// A float as wide as the page, then one that leaves room for i+1
		// words and is less tall than the last of them.
		kids = append(kids, el(sty(float(css.FloatLeft), clearLeft, width(100), height(1))))
		kids = append(kids, el(sty(float(css.FloatLeft), clearLeft, width(100-float64(i+1)), height(float64(i+10)-0.5))))
	}
	for i := range gaps - 1 {
		last += float64(i+10) + 0.5
	}
	var words []*Node
	for i := range gaps {
		words = append(words, el(sty(display(css.InlineBlock), width(1), height(float64(i+10)))))
	}
	rb := boxes(t, doc(append(kids, el(sty(), words...))...), page(100, 6000))
	l := kid(t, rb, 0, 2*gaps).lines[0]
	if got := l.y / px(1); !near(l.y, px(last+1)) {
		t.Errorf("the line starts at %vpx, want %vpx, where the last float does", got, last+1)
	}
}

// TestFloats_BoxStopsAtTheFirstRoomBesideThem places a box that establishes a
// formatting context past many floats too wide for it, beside the first ones
// that leave it room.
func TestFloats_BoxStopsAtTheFirstRoomBesideThem(t *testing.T) {
	const pairs = 40
	var kids []*Node
	for range pairs {
		// Room for the box beside the first of the two, not for its height.
		kids = append(kids, el(sty(float(css.FloatLeft), clearLeft, width(20), height(5))))
		kids = append(kids, el(sty(float(css.FloatLeft), clearLeft, width(80), height(5))))
	}
	kids = append(kids, el(sty(float(css.FloatLeft), clearLeft, width(20), height(50))))
	kids = append(kids, el(sty(float(css.FloatLeft), clearLeft, width(80), height(5))))
	kids = append(kids, el(sty(width(50), height(20), func(s *css.Style) { s.Overflow = css.OverflowHidden })))
	rb := boxes(t, doc(kids...), page(100, 2000))
	if got, want := kid(t, rb, 0, len(kids)-1).y/px(1), 10.0*pairs; !near(px(got), px(want)) {
		t.Errorf("the box starts at %vpx, want %vpx, where the float 20px wide starts", got, want)
	}
}

// TestFloats_BoxGoesBelowThemPastTheWork sets a box below every float, with a
// warning, once the boxes laid out again beside floats passed [maxFitWork].
func TestFloats_BoxGoesBelowThemPastTheWork(t *testing.T) {
	const n = 40
	for _, spent := range []bool{false, true} {
		pb := page(100, 2000)
		e, rb, err := layoutFlow(t.Context(), doc(el(sty(width(50), height(20)))), ahem(t), Options{Page: pb}, pb, nil, nil, css.HorizontalTB)
		if err != nil {
			t.Fatal(err)
		}
		c := &bfc{}
		for i := range n {
			// Each leaves the box room beside it, not beside the next.
			y := float64(20 * i)
			c.add(floatRect{side: css.FloatLeft, x1: px(20), y0: px(y), y1: px(y + 10)})
			c.add(floatRect{side: css.FloatLeft, x1: px(80), y0: px(y + 10), y1: px(y + 20)})
		}
		c.add(floatRect{side: css.FloatLeft, x1: px(20), y0: px(20 * n), y1: px(20*n + 50)})
		if spent {
			e.fitWork = maxFitWork + 1
		}
		b := kid(t, rb, 0, 0)
		e.layoutBFCRoot(b, cblock{w: px(100)}, c, 0)
		want := 20.0 * n
		if spent {
			want += 50
		}
		if !near(b.y, px(want)) || (len(e.warnings) > 0) != spent {
			t.Errorf("work spent %v: the box starts at %vpx with warnings %v, want %vpx", spent, b.y/px(1), e.warnings, want)
		}
	}
}

// TestMulticol_CloneGrowsByEveryBreak grows a cloned box by its edges at each
// column break it crosses, those its own growth adds among them.
func TestMulticol_CloneGrowsByEveryBreak(t *testing.T) {
	t.Parallel()
	auto := func(s *css.Style) { s.Columns.Fill = css.FillAuto }
	clone := func(s *css.Style) { s.BoxDecorationBreak = css.DecorationClone }
	for _, tt := range []struct {
		name           string
		border         float64
		content, grown float64
	}{
		{"10px of content a column", 45, 1000, 99 * 90},
		{"1px of content a column", 60, 81, 101 * 99},
	} {
		rb := boxes(t, doc(el(sty(columns(2, 0), height(100), auto), el(sty(height(tt.content), border(tt.border, css.Solid, black), clone)))), page(400, 200))
		if got, want := kid(t, rb, 0, 0, 0).h/px(1), tt.content+tt.grown; !near(px(got), px(want)) {
			t.Errorf("%s: content height %vpx, want %vpx", tt.name, got, want)
		}
	}
}
