package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
)

// TestMeasureBody_TakesNoEffectPixels checks that a body laid out only to be
// measured is as tall as it is drawn, and leaves the slide the pixels of its
// effects.
func TestMeasureBody_TakesNoEffectPixels(t *testing.T) {
	st := arial(40)
	st.Effects = &css.OfficeEffects{Glow: &css.OfficeGlow{Radius: 10, Color: css.Color{R: 1, A: 1}}}
	sh := box(0, 0, 400, 100, para("Glow", st))
	b := &builder{ctx: t.Context(), doc: deck(&Slide{Shapes: []*Shape{sh}}), fonts: builtFonts(t), warned: map[string]bool{}, metrics: map[string]faceEntry{}}
	b.doc.Effects = EffectsPowerPoint
	measured := b.measureBody(sh.Text, 400, 100, noFit)
	if b.effectPixels != (effect.Page{}) {
		t.Error("a measured body takes pixels")
	}
	drawn := b.layoutBody(sh.Text, 400, 100, noFit)
	if b.effectPixels == (effect.Page{}) {
		t.Error("a drawn body takes no pixels")
	}
	if measured.height != drawn.height {
		t.Errorf("%g points tall measured, %g drawn", measured.height, drawn.height)
	}
}
