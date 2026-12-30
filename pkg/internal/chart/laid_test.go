package chart

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestMeasure_LaysARepeatedTextOnce checks that a text measured again at
// the same width keeps the lines of the first call, whatever its rotation,
// and that the runs drawn from the two blocks share no glyph.
func TestMeasure_LaysARepeatedTextOnce(t *testing.T) {
	rd := &renderer{ctx: context.Background(), fonts: ahem(t), c: &Chart{Rules: OfficeRules}}
	st := TextStyle{Size: 10, Color: typeset.Black}
	a := rd.measure("North", st, 0)
	turned := st
	turned.Rotation = 90
	b := rd.measure("North", turned, 0)
	if &a.lines[0] != &b.lines[0] {
		t.Error("the text was laid out twice")
	}
	if a.style.Rotation != 0 || b.style.Rotation != 90 {
		t.Errorf("rotations %v and %v, want 0 and 90", a.style.Rotation, b.style.Rotation)
	}
	again := rd.measure("North", st, 0)
	first := a.draw(0, 0, alignLeft)[0].(*typeset.Text)
	second := again.draw(0, 0, alignLeft)[0].(*typeset.Text)
	if !typeset.SameGlyphs(first, second) {
		t.Error("the repeated text draws other glyphs")
	}
	if &first.Glyphs[0] == &second.Glyphs[0] {
		t.Error("two drawn runs share their glyphs")
	}
	large := st
	large.Size = 20
	if c := rd.measure("North", large, 0); c.w <= a.w {
		t.Errorf("the text is %v wide at 20 points, %v at 10", c.w, a.w)
	}
}

// TestLayLines_KeepsABoundedNumber checks that the lines kept stay within
// their bounds on a chart of distinct texts, and that a long text is not
// kept.
func TestLayLines_KeepsABoundedNumber(t *testing.T) {
	rd := &renderer{ctx: context.Background(), fonts: ahem(t), c: &Chart{}}
	ts := rd.shapeStyle(TextStyle{Size: 10})
	for i := range maxLaidTexts + 10 {
		rd.layLines("N", ts, float64(i+1))
	}
	if n := len(rd.laid); n != 10 {
		t.Errorf("%d texts kept, want 10", n)
	}
	rd.layLines(strings.Repeat("N", maxLaidLen+1), ts, unboundedWidth)
	if n := len(rd.laid); n != 10 {
		t.Errorf("%d texts kept after a long one, want 10", n)
	}
}
