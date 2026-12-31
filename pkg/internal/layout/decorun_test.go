package layout

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// nested returns a paragraph of n inline boxes inside each other, each of
// style st and holding a word before the next.
func nested(st *css.Style, n int) *Node {
	var in *Node
	for range n {
		kids := []*Node{txt(st, "a ")}
		if in != nil {
			kids = append(kids, in)
		}
		in = el(st, kids...)
	}
	return doc(el(sty(), in))
}

// TestTextDecorations_CostFollowsTheLinesDrawn underlines boxes nested in
// each other: a run inside n of them carries n underlines, the first run of
// each draws it, and the others cost nothing.
func TestTextDecorations_CostFollowsTheLinesDrawn(t *testing.T) {
	fonts := ahem(t)
	allocs := func(st *css.Style) float64 {
		root := nested(st, 200)
		return testing.AllocsPerRun(3, func() {
			if _, err := Layout(context.Background(), root, fonts, Options{Page: page(4000, 400), BrowserRules: true}); err != nil {
				t.Fatal(err)
			}
		})
	}
	plain := allocs(inlineSty())
	lined := allocs(inlineSty(func(s *css.Style) { s.TextDecoration = css.Underline }))
	if lined-plain > 50*200 {
		t.Errorf("%v allocations for 200 underlines, %v without", lined, plain)
	}
}

// TestDecoBaseline_OfEachBoxOnTheLine reads the baseline of each decorating
// box from its fragment on the line, few fragments or many.
func TestDecoBaseline_OfEachBoxOnTheLine(t *testing.T) {
	t.Parallel()
	st := inlineSty(func(s *css.Style) {
		s.TextDecoration, s.VerticalAlign = css.Underline, css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(px(2))}
	})
	for _, n := range []int{fewFrags, 2 * fewFrags} {
		pb := page(4000, 400)
		e, rb, err := layoutFlow(t.Context(), nested(st, n), ahem(t), Options{Page: pb, BrowserRules: true}, pb, nil, nil, css.HorizontalTB)
		if err != nil {
			t.Fatal(err)
		}
		l := kid(t, rb, 0, 0).lines[0]
		p := &painter{e: e}
		it := l.items[len(l.items)-1]
		if len(l.frags) != n || len(it.box.decos) != n {
			t.Fatalf("%d fragments and %d decorations, want %d of each", len(l.frags), len(it.box.decos), n)
		}
		for i, d := range it.box.decos {
			if got, want := p.decoBaseline(it, l, d), l.items[0].baseline-float64(px(2)*float64(i)); !within(got, want) {
				t.Errorf("%d boxes: the baseline of box %d is %v, want %v", n, i, got, want)
			}
		}
	}
}
