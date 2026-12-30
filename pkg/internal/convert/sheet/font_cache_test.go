package sheet

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/models"
)

// TestMeasurer_KeepsTheLatestWidths locks that the width cache keeps
// serving past its bound: a text measured after the cache filled is
// cached too, so the cell that measures it again for its box shapes it
// once, and the cache never holds more than its bound.
func TestMeasurer_KeepsTheLatestWidths(t *testing.T) {
	m := newMeasurer(context.Background(), pinnedFonts(t), "")
	f := font{families: []string{"Liberation Sans"}, size: 10}
	last := ""
	for i := range maxMeasureCache + 10 {
		last = strconv.Itoa(i)
		m.width(f, last)
		if len(m.cache) > maxMeasureCache {
			t.Fatalf("%d widths cached after %d texts, want at most %d", len(m.cache), i+1, maxMeasureCache)
		}
	}
	w, ok := m.cache[measureKey{font: m.key(f), text: last}]
	if !ok {
		t.Fatalf("the last text measured, %q, is not cached", last)
	}
	if want := m.runsWidth(nil); w <= want {
		t.Errorf("cached width %.3f, want more than an empty text's %.3f", w, want)
	}
}

// TestMeasurer_GivesBackWhatItShapes checks that measuring a cell's text,
// whose script changes at every character, keeps no charge for the
// paragraphs it shapes and drops: its width, its printed width and its
// line height. The fonts it draws with stay charged, once.
func TestMeasurer_GivesBackWhatItShapes(t *testing.T) {
	fonts := pinnedFonts(t)
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	m := newMeasurer(ctx, fonts, "")
	f := font{families: []string{"Liberation Sans"}, size: 10}
	measure := func(s string) int64 {
		m.width(f, s)
		m.printedWidth(f, s+"b")
		m.textLineHeight(f, s+"c")
		return mem.Held()
	}
	faces := measure("a中1あ")
	if held := measure(strings.Repeat("a中1あ", 200)); held != faces {
		t.Errorf("measuring the text left %d bytes charged past the fonts' %d", held-faces, faces)
	}
}

// TestMeasurer_StartPage gives nothing back to a page's budget for the long
// text measured on the page before, which that page's holds.
func TestMeasurer_StartPage(t *testing.T) {
	first, _, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	m := newMeasurer(first, pinnedFonts(t), "")
	f := font{families: []string{"Liberation Sans"}, size: 10}
	m.para(f, strings.Repeat("ab ", longText))
	if m.lastCost == 0 {
		t.Fatal("the long text is not charged")
	}
	second, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	m.startPage(second)
	m.para(f, "short")
	if held := mem.Held(); held < 0 {
		t.Errorf("the page's budget holds %d bytes, want 0 at least", held)
	}
}

// TestMeasurer_KeepsShortTexts shapes a short text once however many texts are
// shaped between its cells, and keeps no more texts than its bound, no long
// one, and the text a cell sets is its own.
func TestMeasurer_KeepsShortTexts(t *testing.T) {
	m := newMeasurer(t.Context(), pinnedFonts(t), "")
	f := font{families: []string{"Liberation Sans"}, size: 10}
	bold := f
	bold.bold = true
	paid, _ := m.para(f, "Paid")
	m.para(f, "Open")
	if p, _ := m.para(f, "Paid"); p != paid {
		t.Error("the text is shaped again")
	}
	if p, _ := m.para(bold, "Paid"); p == paid {
		t.Error("the bold text is that of the regular face")
	}
	a, b := paid.Line(0, paid.Len(), false), paid.Line(0, paid.Len(), false)
	a.Spans[0].Text.Origin.X = 7
	if a.Spans[0].Text == b.Spans[0].Text || &a.Spans[0].Text.Glyphs[0] == &b.Spans[0].Text.Glyphs[0] {
		t.Error("two cells share one text")
	}
	m.para(f, strings.Repeat("a", maxShapedLen+1))
	for k := range m.shaped {
		if len(k.text) > maxShapedLen {
			t.Errorf("a text of %d bytes is kept, want %d at most", len(k.text), maxShapedLen)
		}
	}
	for i := range maxShapedTexts + 10 {
		m.para(f, strconv.Itoa(i))
		if len(m.shaped) > maxShapedTexts {
			t.Fatalf("%d texts kept, want %d at most", len(m.shaped), maxShapedTexts)
		}
	}
}

// TestMeasurer_CountsRepeatedTexts names, for a missing family, the face that
// drew most of its cells' characters, those of a repeated text counted for
// each cell.
func TestMeasurer_CountsRepeatedTexts(t *testing.T) {
	var missing text.Substitutions
	m := newMeasurer(t.Context(), pinnedFonts(t).Recording(&missing), "")
	f := font{families: []string{"No Such Family"}, size: 10}
	latin := m.fonts.Match(m.textStyle(f)).Family()
	m.para(f, "中中中中")
	for range 5 {
		m.para(f, "ab")
		m.para(f, "c")
	}
	got := missing.List()
	if len(got) != 1 || got[0].Replacement != latin {
		t.Errorf("%+v recorded, want %s to stand in, which drew 15 of 19 characters", got, latin)
	}
}
