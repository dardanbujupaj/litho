package layout

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// drawn returns how many glyphs the pages of res draw.
func drawn(res *Result) (glyphs int) {
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				glyphs += len(v.Glyphs)
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	for _, pg := range res.Pages {
		walk(pg.Content)
	}
	return glyphs
}

// TestLayout_LongContentIsWhole locks a paragraph of more than 100,000 lines
// and a line of more than 65,536 glyphs: every glyph is drawn, without a
// warning.
func TestLayout_LongContentIsWhole(t *testing.T) {
	t.Parallel()
	if raceEnabled {
		t.Skip("no goroutine of its own to race with")
	}
	const lines, glyphs = 100_100, 70_000
	small := func(s *css.Style) { s.LineHeight = css.Pts(1); s.FontSize = 1 }
	res := runWith(t, doc(el(sty(width(1), small), txt(inlineSty(small), strings.Repeat("A ", lines)))), Options{Page: page(20, 10_000)})
	// A letter a line, and the space the line hangs.
	if n := drawn(res); n != 2*lines-1 || len(res.Warnings) != 0 {
		t.Errorf("%d glyphs drawn, warnings %v, want %d and none", n, res.Warnings, 2*lines-1)
	}
	res = runWith(t, doc(el(sty(small), txt(inlineSty(small), strings.Repeat("A", glyphs)))), Options{Page: page(20, 100)})
	if n := drawn(res); n != glyphs || len(res.Warnings) != 0 {
		t.Errorf("%d letters drawn, warnings %v, want %d and none", n, res.Warnings, glyphs)
	}
}
