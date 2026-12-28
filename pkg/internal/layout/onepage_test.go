package layout

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestOnePage_LaysEveryPageBreakOutOnOnePage(t *testing.T) {
	t.Parallel()
	named := func(name string, br css.Break) func(*css.Style) {
		return func(s *css.Style) { s.Page, s.BreakBefore = name, br }
	}
	shared := sty(height(10), named("", css.Page))
	cols := sty(func(s *css.Style) {
		s.Columns.Count, s.Columns.Fill = 2, css.FillAuto
	})
	root := doc(
		el(sty(height(10), named("a", css.BreakAuto))),
		el(shared),
		el(sty(height(10), named("b", css.RightPage))),
		el(sty(height(10), named("", css.LeftPage), func(s *css.Style) { s.BreakAfter = css.BreakAvoidPage })),
		el(shared),
		el(cols, el(sty(height(10))), el(sty(height(10), named("", css.Column)))),
	)
	if err := OnePage(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	body := root.Children[0]
	if body.Children[1].Style != body.Children[4].Style {
		t.Error("a style two nodes shared is no longer shared")
	}
	if body.Children[5].Style.Columns.Fill != css.FillBalance {
		t.Error("columns filled in turn, want balanced")
	}
	if br := body.Children[5].Children[1].Style.BreakBefore; br != css.Column {
		t.Errorf("column break %v, want kept", br)
	}
	res, err := Layout(context.Background(), root, ahem(t), Options{Page: page(20, 1000), FitFirstPage: true})
	if err != nil {
		t.Fatal(err)
	}
	// The same blocks with no break, no page name and balanced columns.
	plain := doc(
		el(sty(height(10))), el(sty(height(10))), el(sty(height(10))), el(sty(height(10))), el(sty(height(10))),
		el(sty(func(s *css.Style) { s.Columns.Count = 2 }), el(sty(height(10))), el(sty(height(10), named("", css.Column)))),
	)
	want, err := Layout(context.Background(), plain, ahem(t), Options{Page: page(20, 1000), FitFirstPage: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pages) != 1 || !near(res.Pages[0].Height, want.Pages[0].Height) || res.Pages[0].Height < px(60) {
		t.Errorf("%d pages, the first %v tall; want one page %v tall", len(res.Pages), res.Pages[0].Height, want.Pages[0].Height)
	}
}

func TestOnePage_EndsWithItsContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := OnePage(ctx, doc(el(sty()))); err == nil {
		t.Error("no error from an ended context")
	}
}

// TestPart_KeepsWhatRunsPastItsPage keeps every line of a part longer than
// its page, in each writing mode, past the side its lines run to, the first
// line where a part of one page has it.
func TestPart_KeepsWhatRunsPastItsPage(t *testing.T) {
	t.Parallel()
	const lines, pitch = 40, 7.5 // points for a line of 10 pixels
	for _, tc := range []struct {
		wm     css.WritingMode
		dx, dy float64
	}{
		{css.HorizontalTB, 0, 1}, {css.VerticalRL, -1, 0}, {css.VerticalLR, 1, 0}, {css.SidewaysRL, -1, 0}, {css.SidewaysLR, 1, 0},
	} {
		part := func(n int) []typeset.Point {
			root := sty(func(s *css.Style) { s.WritingMode = tc.wm }, font(10), fg(red))
			var kids []*Node
			for i := range n {
				kids = append(kids, el(sty(func(s *css.Style) { s.WritingMode = tc.wm }, font(10)), txt(sty(func(s *css.Style) { s.WritingMode = tc.wm }, font(10)), fmt.Sprintf("X%d", i))))
			}
			res, err := Part(context.Background(), el(root, kids...), ahem(t), Options{Page: PageBox{Width: 100, Height: 100}})
			if err != nil {
				t.Fatal(err)
			}
			var at []typeset.Point
			var walk func(frags []typeset.Fragment, m typeset.Matrix)
			walk = func(frags []typeset.Fragment, m typeset.Matrix) {
				for _, f := range frags {
					switch v := f.(type) {
					case *typeset.Text:
						at = append(at, typeset.Point{X: m.A*v.Origin.X + m.C*v.Origin.Y + m.E, Y: m.B*v.Origin.X + m.D*v.Origin.Y + m.F})
					case *typeset.Group:
						g := v.Transform
						walk(v.Content, typeset.Matrix{
							A: m.A*g.A + m.C*g.B, B: m.B*g.A + m.D*g.B, C: m.A*g.C + m.C*g.D, D: m.B*g.C + m.D*g.D,
							E: m.A*g.E + m.C*g.F + m.E, F: m.B*g.E + m.D*g.F + m.F,
						})
					}
				}
			}
			walk(res.Pages[0].Content, typeset.Identity)
			return at
		}
		first, all := part(1), part(lines)
		if len(all) != lines || len(first) != 1 {
			t.Errorf("%v: %d lines kept, want %d", tc.wm, len(all), lines)
			continue
		}
		if !near(all[0].X, first[0].X) || !near(all[0].Y, first[0].Y) {
			t.Errorf("%v: the first line at %v %v, want %v %v", tc.wm, all[0].X, all[0].Y, first[0].X, first[0].Y)
		}
		last := all[lines-1]
		if dx, dy := last.X-all[0].X, last.Y-all[0].Y; !near(dx, tc.dx*pitch*(lines-1)) || !near(dy, tc.dy*pitch*(lines-1)) {
			t.Errorf("%v: the last line %v %v from the first", tc.wm, dx, dy)
		}
	}
}
