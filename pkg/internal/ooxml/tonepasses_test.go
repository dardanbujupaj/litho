package ooxml

import (
	"image"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestBlipTonesCountEachPass counts the pixels of a picture once for each
// blipPassChanges of the effects that read them, as [BlipColors] does.
func TestBlipTonesCountEachPass(t *testing.T) {
	t.Parallel()
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	src, err := typeset.EncodeImage(ctx, image.NewNRGBA(image.Rect(0, 0, 10, 10)))
	if err != nil {
		t.Fatal(err)
	}
	pic := &layout.Picture{Width: 10, Height: 10, Source: src}
	blip := mustParse(t, `<a:blip xmlns:a="`+NSA+`">`+strings.Repeat(`<a:grayscl/>`, 2*blipPassChanges+1)+`</a:blip>`)
	held := func(e *Element) (css.Color, bool) { return SchemeColor(e, nil) }
	if BlipTones(ctx, nil, pic, blip, held, false) == pic {
		t.Fatal("the picture keeps its colors")
	}
	const passes = 3 * 10 * 10
	if mem.TakeEffectPixels(effect.MaxDocumentPixels-passes+1, effect.MaxDocumentPixels) {
		t.Error("the effects count under three passes")
	}
	if !mem.TakeEffectPixels(effect.MaxDocumentPixels-passes, effect.MaxDocumentPixels) {
		t.Error("the effects count over three passes")
	}
}
