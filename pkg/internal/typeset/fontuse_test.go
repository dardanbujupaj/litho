package typeset_test

import (
	"image/color"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestColourGlyphs_ColumnAlone checks the outline glyphs of a colour font are
// drawn when a column of upright glyphs is all that shows them: the font of
// the vertical writing mode is written without one of the horizontal mode
// having been asked for.
func TestColourGlyphs_ColumnAlone(t *testing.T) {
	t.Parallel()
	_, layers := colourFaces(t)
	txt := run(t, layers, 72, typeset.Point{X: 144, Y: 144}, "A")
	txt.Plain, txt.Upright = true, true
	txt.Color = typeset.Color{B: 1, A: 1}
	img := render(t, open(t, write(t, &typeset.Document{Pages: []*typeset.Page{letter(txt)}})), 1)
	blue := 0
	for y := range 288 {
		for x := range 288 {
			if near(img, x, y, color.NRGBA{B: 255, A: 255}, 8) {
				blue++
			}
		}
	}
	if blue == 0 {
		t.Error("the column of a colour font paints nothing")
	}
}
