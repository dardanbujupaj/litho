package layout

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func clipText(s *css.Style) { s.BackgroundClip = css.TextEdge }

func transparent(s *css.Style) { s.Color = css.Color{} }

// rowsOf returns n rows of the pattern line, then m blank rows of its
// width.
func rowsOf(line string, n, m int) string {
	rows := strings.Repeat(line+"\n", n) + strings.Repeat(strings.Repeat("_", len(line))+"\n", m)
	return strings.TrimSuffix(rows, "\n")
}

func TestBackgroundClip_Text(t *testing.T) {
	// The background paints under the glyphs alone, Ahem's squares here,
	// of the box, its inline blocks and its relatively positioned boxes
	// (CSS Backgrounds 4, 2.4).
	ib := sty(display(css.InlineBlock), transparent)
	rel := inlineSty(transparent, func(s *css.Style) {
		s.Position = css.Relative
		s.Left = css.Pts(px(-10))
	})
	block := func(kids ...*Node) *Node {
		return doc(el(sty(width(30), bg(lime), clipText, transparent), kids...))
	}
	both := rowsOf("GGGGGGGGGG__________GGGGGGGGGG", 10, 10)
	tests := []struct {
		name string
		root *Node
		want string
	}{
		{"block", block(txt(sty(transparent), "X X")), both},
		{"inline block", block(txt(sty(transparent), "X "), el(ib, txt(ib, "X"))), both},
		{
			"relative", block(txt(sty(transparent), "X "), el(rel, txt(rel, "X"))),
			rowsOf("GGGGGGGGGGGGGGGGGGGG__________", 10, 10),
		},
		{"no text", doc(el(sty(width(30), height(10), bg(lime), clipText))), rowsOf(strings.Repeat("_", 30), 20, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertPixels(t, run(t, tt.root, page(30, 20)), 1, tt.want)
		})
	}
}

// TestBackgroundClip_TextOnATableRow locks that the background of a table
// row under background-clip: text paints under the glyphs of its cells
// alone (CSS Backgrounds 4, 2.1), not over the cells' rectangles.
func TestBackgroundClip_TextOnATableRow(t *testing.T) {
	root := doc(table(nil, tr(mods(bg(lime), clipText), td(mods(transparent), "X X"))))
	assertPixels(t, run(t, root, page(30, 20)), 1, rowsOf("GGGGGGGGGG__________GGGGGGGGGG", 10, 10))
}

// TestText_TransparentStaysText locks that under BrowserRules text in a
// transparent colour, a heading whose background clips to its glyphs
// among others, paints nothing and is still its element's text: written
// invisible (ISO 32000-1, 9.3.6, text rendering mode 3) and tagged (ISO
// 14289-1, 7.1), as Chromium writes it. Office rules write none.
//
// # Corpus evidence
//
//   - litho/html borders-cards: two headings of background-clip: text and
//     a transparent colour lost their text, the first its H1, which left
//     its first heading of level 2 and failed PDF/UA-1, 7.4.2; Chromium's
//     PDF holds both texts.
func TestText_TransparentStaysText(t *testing.T) {
	st := sty(transparent, bg(lime), clipText)
	for _, browser := range []bool{true, false} {
		res := runWith(t, doc(role("H1", el(st, txt(st, "X")))), Options{Page: page(30, 20), BrowserRules: browser})
		var texts []*typeset.Text
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch v := f.(type) {
				case *typeset.Text:
					texts = append(texts, v)
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(res.Pages[0].Content)
		if !browser {
			if len(texts) != 0 {
				t.Errorf("Office rules wrote %d text runs, want none", len(texts))
			}
			continue
		}
		assertPixels(t, res, 1, rowsOf("GGGGGGGGGG____________________", 10, 10))
		if len(texts) != 1 || !texts[0].Invisible || texts[0].Parent == nil || texts[0].Parent.Role != "H1" {
			t.Fatalf("texts %+v, want the heading's text, invisible and tagged", texts)
		}
	}
}

// TestBackgroundClip_TextOfManyPages locks that a background clipped to a text
// of more than 20,000 glyphs over many pages paints under every glyph, each
// page clipping to its own.
func TestBackgroundClip_TextOfManyPages(t *testing.T) {
	const n = 30_000
	root := doc(el(sty(width(40), bg(lime), clipText, transparent), txt(sty(transparent), strings.Repeat("XX ", n/2))))
	res := run(t, root, page(40, 1000))
	var ops int
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			if g, ok := f.(*typeset.Group); ok {
				if g.Clip != nil && len(g.Clip.Ops) > 5 {
					ops += len(g.Clip.Ops)
				}
				walk(g.Content)
			}
		}
	}
	for _, pg := range res.Pages {
		walk(pg.Content)
	}
	// A square of Ahem is six operations.
	if len(res.Warnings) != 0 || ops != 6*n {
		t.Errorf("%d pages clip to %d operations, warnings %v, want %d and none", len(res.Pages), ops, res.Warnings, 6*n)
	}
	last := res.Pages[len(res.Pages)-1]
	assertPixels(t, &Result{Pages: []*typeset.Page{last}}, 1, rowsOf(strings.Repeat("G", 20)+strings.Repeat("_", 20), 1000, 0))
}

func TestBackgroundClip_TextFarBelow(t *testing.T) {
	// The background shows under the text of every descendant, however
	// deep.
	n := txt(sty(transparent), "X")
	for range 300 {
		n = el(sty(transparent), n)
	}
	root := doc(el(sty(width(30), bg(lime), clipText, transparent), n))
	assertPixels(t, run(t, root, page(30, 20)), 1, rowsOf("GGGGGGGGGG____________________", 10, 10))
}

// TestGlyphFace_ReadsEachOutlineOnce locks that a face reads the outline of
// a glyph once for all the lines that cross it, with the extent of its
// points, and forgets the outlines it holds past [maxHeldSegments].
func TestGlyphFace_ReadsEachOutlineOnce(t *testing.T) {
	e, rb := engineBoxes(t, doc(el(sty(), txt(sty(), "x"))), page(100, 100))
	it := kid(t, rb, 0, 0).lines[0].items[0]
	f, gid := e.outlineFace(it.text.Face), it.text.Glyphs[0].GID
	o := f.outline(gid)
	if o.yMin != -200 || o.yMax != 800 || len(o.segments) == 0 {
		t.Errorf("the Ahem square spans %v to %v in %d segments", o.yMin, o.yMax, len(o.segments))
	}
	if f.outline(gid) != o || f.held != len(o.segments) {
		t.Errorf("the outline is read twice, %d segments held", f.held)
	}
	f.held = maxHeldSegments
	other := f.outline(0)
	if len(f.glyphs) != 1 || f.held != len(other.segments) {
		t.Errorf("%d outlines and %d segments held past the limit", len(f.glyphs), f.held)
	}
}

// TestBackgroundClip_TextOfALongInline locks that each fragment of an
// inline box clips its background to the glyphs of the lines that reach it,
// not to the whole text of the box, and that an inline block beside the box
// clips nothing.
func TestBackgroundClip_TextOfALongInline(t *testing.T) {
	const lines = 200
	in := inlineSty(bg(lime), clipText, transparent)
	e, rb := engineBoxes(t, doc(el(sty(), el(in, txt(in, strings.TrimSpace(strings.Repeat("XX ", lines)))))), page(20, 5000))
	b := kid(t, rb, 0, 0)
	if len(b.lines) != lines {
		t.Fatalf("%d lines, want %d", len(b.lines), lines)
	}
	p := &painter{e: e}
	l := b.lines[lines/2]
	clip := p.textClip(l.frags[0].box, typeset.Rect{X: l.x, Y: l.y, Width: l.w, Height: l.h})
	squares := 0
	for _, op := range clip.Ops {
		if op.Kind == typeset.MoveTo {
			squares++
		}
	}
	if squares != 2 {
		t.Errorf("a line of two glyphs is clipped to %d", squares)
	}
	ib := sty(display(css.InlineBlock), transparent, func(s *css.Style) {
		s.Position, s.Left = css.Relative, css.Pts(px(-10))
	})
	root := doc(el(sty(width(30)), el(in, txt(in, "X ")), el(ib, txt(ib, "X"))))
	assertPixels(t, run(t, root, page(30, 20)), 1, rowsOf("GGGGGGGGGG____________________", 10, 10))
}
