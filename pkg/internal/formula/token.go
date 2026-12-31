package formula

import (
	"fmt"
	"unicode"
	"unicode/utf8"

	gofont "github.com/go-text/typesetting/font"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxLineWidth is the width a token is shaped in. MathML Core, 2.2.2
// treats white-space as nowrap on every MathML element; the few tokens
// [text.Fonts.Layout] breaks all the same, past 65536 points or 1024
// characters without a break, are shaped again whole ([layouter.shapeWhole]).
const maxLineWidth = 1e6

// token lays out the token element e, styled st, by the layout of mtext
// (MathML Core, 3.2.1.1), its text transformed by text-transform:
// math-auto first (4.2).
func (l *layouter) token(e *Element, st *Style) *box {
	s := collapseSpace(e.Text)
	if st.MathAuto {
		if c, ok := oneRune(s); ok {
			if r, ok := ItalicForm(c); ok {
				if st.FontVariants {
					it := *st
					it.Italic = true
					st = &it
				} else {
					s = string(r)
				}
			}
		}
	}
	b := l.textBox(s, st)
	if e.Name != "mo" {
		// Under distances, text takes its font's box; an operator, a
		// symbol, keeps its ink.
		l.faceOf(st).fontBoxed(b, st.Size, 0)
	}
	return b
}

// oneRune returns the character of s when it holds one alone.
func oneRune(s string) (rune, bool) {
	r, n := utf8.DecodeRuneInString(s)
	return r, n > 0 && n == len(s)
}

// textBox shapes s in st and returns its box: its advance, and its ink
// above and below the baseline as its ink and line metrics (MathML Core,
// 3.2.1.1). A text of one glyph takes that glyph's italics correction and
// top accent attachment from the MATH table of the first available font
// when it is drawn in that font.
//
// A right-to-left element's text is shaped as a right-to-left paragraph,
// so that the bidirectional algorithm orders it and the shaper draws the
// mirrored glyph of each character the Unicode Character Database marks
// Bidi_Mirrored, or the font's rtlm substitute (MathML 4, 3.1.5.2: each
// token is a run of its own, its mirrored characters drawn mirrored;
// OpenType, rtlm), as Chromium draws a formula of dir="rtl".
//
// A character the first available font lacks is drawn in another face
// that covers it, as in the text around the formula. One that no
// face covers is drawn as the missing glyph and reported as omitted.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 draws math
//     dir="rtl" holding ( x ≤ 12 ) as (12 ≥ x) read from the left, the
//     parentheses around a fraction mirrored too, and keeps the surd of
//     DejaVu Math TeX Gyre, which has no rtlm, unmirrored.
func (l *layouter) textBox(s string, st *Style) *box {
	b := &box{}
	if s == "" {
		return b
	}
	lines, rep, err := l.shape(s, st)
	if err != nil {
		l.fail(fmt.Errorf("shaping a formula token: %w", err))
		return b
	}
	if len(rep.MissingGlyphs) > 0 {
		l.warn(warn.MissingGlyph, warn.Omitted, fmt.Sprintf("no font covers %q of a formula: drawn as the font's missing-glyph box", string(rep.MissingGlyphs)))
	}
	if len(lines) == 0 {
		return b
	}
	line := lines[0]
	b.w = line.Width
	first := true
	glyphCount := 0
	var only uint16
	var onlyKey string
	for _, run := range line.Runs {
		glyphCount += len(run.Glyphs)
		if len(run.Glyphs) > 0 {
			only, onlyKey = run.Glyphs[0].GID, run.Face.Key
		}
		g := l.s.program(l.mem, run.Face)
		if g == nil {
			continue
		}
		k := run.Size / float64(g.Upem())
		for i, gl := range run.Glyphs {
			ext, ok := g.GlyphExtents(gofont.GID(gl.GID))
			if !ok || ext.Height == 0 {
				continue
			}
			top := float64(float64(ext.YBearing) * k)
			bottom := float64(float64(ext.YBearing+ext.Height) * k)
			y := run.GlyphY(i)
			asc, desc := top-y, y-bottom
			if first {
				b.inkAsc, b.inkDesc, first = asc, desc, false
				continue
			}
			b.inkAsc, b.inkDesc = max(b.inkAsc, asc), max(b.inkDesc, desc)
		}
	}
	// The text stack charged the runs as it laid them out.
	b.asc, b.desc = b.inkAsc, b.inkDesc
	if glyphCount == 1 {
		if f := l.faceOf(st); f != nil && f.ts.Key == onlyKey {
			b.glyph = &kernGlyph{face: f, gid: only, size: st.Size}
			if v, ok := f.math.ItalicsCorrection(only); ok {
				b.italic = f.units(float64(v), st.Size)
			}
			if v, ok := f.math.TopAccentAttachment(only); ok {
				b.accent, b.hasAccent = f.units(float64(v), st.Size), true
			}
		}
	}
	if st.Hidden {
		return b
	}
	b.items = make([]item, 0, len(line.Runs))
	for _, run := range line.Runs {
		b.items = append(b.items, item{x: run.Origin.X, y: run.Origin.Y, run: run})
	}
	return b
}

// rlm is U+200F RIGHT-TO-LEFT MARK, a strong right-to-left character of
// no width that sets the direction of the paragraph it starts.
const rlm = "\u200f"

// longToken is how many bytes of text a token holds before it is shaped whole,
// white space or not: [text.Fonts.Layout] reads a line again at each of its
// break opportunities, so a token of n words would cost n squared.
const longToken = 4096

// shape lays s out in st on one line: in a right-to-left paragraph, the
// mark that makes it one left out of the glyphs, when st is right to
// left.
//
// A word, what most tokens hold, is shaped whole, which draws the same glyphs
// for a third of the memory. A word with a character no font covers goes
// through [text.Fonts.Layout], which gives a missing glyph at its end no room.
func (l *layouter) shape(s string, st *Style) ([]text.Line, text.Report, error) {
	if long := len(s) > longToken; long || !st.RTL && isWord(s) {
		line, rep, err := l.shapeWhole(s, st)
		if err != nil {
			return nil, rep, err
		}
		lines := []text.Line{line}
		if long || len(rep.MissingGlyphs)+len(rep.MissingEmoji) == 0 {
			return lines, rep, nil
		}
		l.releaseRuns(lines)
	}
	run := text.Run{Text: s, Style: textStyle(st)}
	if st.RTL {
		run.Text = rlm + s
	}
	lines, rep, err := l.s.fonts.Layout(l.ctx, []text.Run{run}, maxLineWidth, text.Options{})
	if err != nil {
		return nil, rep, err
	}
	if len(lines) > 1 {
		l.releaseRuns(lines)
		line, rep, err := l.shapeWhole(s, st)
		if err != nil {
			return nil, rep, err
		}
		return []text.Line{line}, rep, nil
	}
	if st.RTL {
		for _, line := range lines {
			for _, run := range line.Runs {
				run.KeepGlyphs(func(i int) bool { return run.GlyphText(i) != rlm })
			}
		}
	}
	return lines, rep, nil
}

// isWord reports whether every character of s is one a font draws: no white
// space, no control and no format character.
func isWord(s string) bool {
	for _, r := range s {
		if !unicode.IsGraphic(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// shapeWhole lays s out in st on one line however long it is, by a shaping
// that breaks no line: the lines of [text.Fonts.Layout] set end to end would
// miss the spaces that hang at each break, and the kerning across it.
func (l *layouter) shapeWhole(s string, st *Style) (text.Line, text.Report, error) {
	dir := text.DirectionAuto
	if st.RTL {
		dir = text.RightToLeft
	}
	p, rep, err := l.s.fonts.Shape(l.ctx, []text.ParagraphRun{{Text: s, Style: textStyle(st)}}, text.ParagraphOptions{Direction: dir})
	if err != nil {
		return text.Line{}, rep, err
	}
	defer p.Release()
	whole := p.Line(0, p.Len(), false)
	// A line has no error to return: the budget holds its refusal.
	if err := l.mem.Err(); err != nil {
		return text.Line{}, rep, err
	}
	line := text.Line{Width: whole.Width}
	for _, sp := range whole.Spans {
		if sp.Text != nil {
			line.Runs = append(line.Runs, sp.Text)
		}
	}
	return line, rep, nil
}

// releaseRuns gives back what the text stack charged for the runs of lines,
// which the box does not keep.
func (l *layouter) releaseRuns(lines []text.Line) {
	if limits.LayoutRuns(l.ctx) {
		return
	}
	var cost int64
	for _, line := range lines {
		for _, run := range line.Runs {
			cost += limits.TextCost(1, int64(len(run.Glyphs)))
		}
	}
	l.mem.Release(cost)
	limits.RunTallyFrom(l.ctx).Add(-cost)
}

// mirroredGlyph returns the glyph of f the shaper draws for r in a
// right-to-left run: its Bidi_Mirrored pair's or its rtlm substitute,
// else its own; ok is false when r is drawn in another face.
func (l *layouter) mirroredGlyph(f *face, r rune, st *Style) (uint16, bool) {
	lines, _, err := l.shape(string(r), st)
	if err != nil {
		l.fail(fmt.Errorf("shaping a formula token: %w", err))
		return 0, false
	}
	if len(lines) == 0 {
		return 0, false
	}
	for _, run := range lines[0].Runs {
		if run.Face == nil || run.Face.Key != f.ts.Key {
			continue
		}
		if len(run.Glyphs) > 0 {
			return run.Glyphs[0].GID, true
		}
	}
	return 0, false
}
