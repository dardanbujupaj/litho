package formula

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// drawnText returns the text of the glyphs b draws, from left to right, and
// the right end of the last glyph's origin.
func drawnText(b *Box) (s string, last float64) {
	type glyph struct {
		x float64
		s string
	}
	var gs []glyph
	for _, f := range b.Draw(0, 0) {
		if t, ok := f.(*typeset.Text); ok {
			for i, g := range t.Glyphs {
				gs = append(gs, glyph{x: t.Origin.X + g.X, s: t.GlyphText(i)})
			}
		}
	}
	slices.SortStableFunc(gs, func(a, b glyph) int {
		switch {
		case a.x < b.x:
			return -1
		case a.x > b.x:
			return 1
		}
		return 0
	})
	var out strings.Builder
	for _, g := range gs {
		out.WriteString(g.s)
		last = g.x
	}
	return out.String(), last
}

// TestToken_LongTextDrawnWhole draws every character of a token longer than
// the text stack breaks a line at, on one line, the spaces at the breaks
// among them, and charges the glyphs it keeps alone.
func TestToken_LongTextDrawnWhole(t *testing.T) {
	s := dejavu(t)
	for name, c := range map[string]struct {
		text string
		size float64
		rtl  bool
	}{
		"a word of 5,000 characters": {text: strings.Repeat("abcde", 1000), size: 10},
		"words wider than a line":    {text: strings.TrimSpace(strings.Repeat("abcd ", 200)), size: 1000},
		"digits right to left":       {text: strings.Repeat("12345", 1000), size: 10, rtl: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
			defer done()
			st := mathStyle("DejaVu Sans", c.size)
			st.RTL = c.rtl
			unit, repeats := c.text[:5], float64(len(c.text)+1)/5
			one := lay(t, s, el("math", tok("mtext", unit+unit)), st).Width - lay(t, s, el("math", tok("mtext", unit)), st).Width
			if strings.HasSuffix(unit, " ") {
				one = lay(t, s, el("math", tok("mtext", unit+unit+"a")), st).Width - lay(t, s, el("math", tok("mtext", unit+"a")), st).Width
			}
			// The first layout holds what it reads of the fonts.
			if _, err := s.Layout(ctx, el("math", tok("mtext", c.text)), st); err != nil {
				t.Fatal(err)
			}
			before := mem.Held()
			b, err := s.Layout(ctx, el("math", tok("mtext", c.text)), st)
			if err != nil {
				t.Fatal(err)
			}
			got, last := drawnText(b)
			if got != c.text {
				t.Errorf("draws %d characters, want the %d of the token", len(got), len(c.text))
			}
			if want := one * repeats; math.Abs(b.Width-want) > one || last > b.Width {
				t.Errorf("%g wide, its last glyph at %g, want about %g", b.Width, last, want)
			}
			var runs, glyphs int64
			for _, f := range b.Draw(0, 0) {
				if r, ok := f.(*typeset.Text); ok {
					runs, glyphs = runs+1, glyphs+int64(len(r.Glyphs))
				}
			}
			if held, want := mem.Held()-before, limits.TextCost(runs, glyphs)+2*boxCost; held != want {
				t.Errorf("holds %d bytes, want %d", held, want)
			}
		})
	}
}

// TestShape_AWordShapedWholeIsItsLine draws a word shaped whole as the line the
// text stack lays it out on: the same glyphs of the same faces at the same
// places.
func TestShape_AWordShapedWholeIsItsLine(t *testing.T) {
	s := dejavu(t)
	l := newLayouter(t.Context(), s)
	words := []string{"sin", "fi", "f(x)", "1,234.5", "∑", "𝑥", "≠", "x\u0338", "אב", "a∘ב", "Ա", "\U0001d538𝑥"}
	for r := '!'; r <= '~'; r++ {
		words = append(words, string(r), string(r)+"A"+string(r))
	}
	for _, family := range []string{"DejaVu Math TeX Gyre", "DejaVu Serif"} {
		st := mathStyle(family, 10.3)
		for _, w := range words {
			lines, _, err := s.fonts.Layout(t.Context(), []text.Run{{Text: w, Style: textStyle(&st)}}, maxLineWidth, text.Options{})
			if err != nil {
				t.Fatal(err)
			}
			whole, _, err := l.shapeWhole(w, &st)
			if err != nil {
				t.Fatal(err)
			}
			if len(lines) != 1 || lines[0].Width != whole.Width || !reflect.DeepEqual(lines[0].Runs, whole.Runs) {
				t.Errorf("%q in %s: %g wide in %d runs whole, %g in %d by lines", w, family, whole.Width, len(whole.Runs), lines[0].Width, len(lines[0].Runs))
			}
		}
	}
}
