package layout

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// noted returns n paragraphs that each call a footnote, in a block of style
// st.
func noted(st *css.Style, n int) *Node {
	paras := make([]*Node, 0, n)
	block := sty()
	for i := range n {
		c := call("c", "")
		c.Footnote = el(block, txt(block, fmt.Sprintf("n%d", i)))
		paras = append(paras, el(block, txt(block, "word "), c, txt(block, " more words")))
	}
	return doc(el(st, paras...))
}

// TestFootnote_ColumnsMeasureEachBodyOnce lays out footnotes called in
// balanced columns, whose content is laid out over and over, with little
// more than the glyphs the same footnotes take outside columns: a body is
// measured once, not in every area it takes part in.
func TestFootnote_ColumnsMeasureEachBodyOnce(t *testing.T) {
	t.Parallel()
	fonts := ahem(t)
	peak := func(st *css.Style) int64 {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		if _, err := Layout(ctx, noted(st, 300), fonts, Options{Page: page(400, 600)}); err != nil {
			t.Fatal(err)
		}
		return mem.Peak()
	}
	flat := peak(sty())
	columns := peak(sty(func(s *css.Style) { s.Columns.Count, s.ColumnGap = 2, css.Pts(px(10)) }))
	if columns > 2*flat {
		t.Errorf("footnotes in columns charge %d bytes, %d outside", columns, flat)
	}
}

// TestFootnote_StackedHeight measures areas of bodies that stack as laying
// them out does, and leaves to the layout the bodies that do not.
func TestFootnote_StackedHeight(t *testing.T) {
	t.Parallel()
	margins := func(top float64) *css.Style {
		return sty(func(s *css.Style) { s.Margin[css.Top], s.Margin[css.Bottom] = css.Pts(px(top)), css.Pts(px(3)) })
	}
	shared, other := margins(7), margins(20)
	body := func(text string) *Node { return el(shared, txt(shared, text)) }
	long := strings.Repeat("words of a note ", 12)
	floated := sty(func(s *css.Style) { s.Float = css.FloatLeft })
	tests := []struct {
		name   string
		bodies []*Node
		stacks bool
	}{
		{"one body", []*Node{body("a")}, true},
		{"lines and margins", []*Node{body("a"), body(long), body("b"), body(long)}, true},
		{"a float reaches the next body", []*Node{body("a"), el(shared, el(floated, txt(floated, long))), body("b")}, false},
		{"margins of their own", []*Node{body("a"), el(other, txt(other, "b"))}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var kids []*Node
			for _, b := range tt.bodies {
				c := call("c", "")
				c.Footnote = b
				kids = append(kids, c)
			}
			pb := page(200, 800)
			e, _, err := layoutFlow(t.Context(), doc(el(sty(), kids...)), ahem(t), Options{Page: pb}, pb, nil, nil, css.HorizontalTB)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range e.foot.calls {
				e.meet(c)
			}
			st := e.areaStyle(0)
			got, ok := e.stackedHeight(0, e.foot.calls, st)
			if ok != tt.stacks {
				t.Fatalf("stacks: %v, want %v", ok, tt.stacks)
			}
			if want := e.areaHeightOf(0, e.foot.calls, st); ok && !within(got, want) {
				t.Errorf("height %v, want %v", got, want)
			}
		})
	}
}
