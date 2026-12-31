package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_NotesPageShapes checks that a shape put on a notes page is drawn
// on that page alone, at its own place.
func TestConvert_NotesPageShapes(t *testing.T) {
	t.Parallel()
	red := css.Color{R: 1, A: 1}
	doc := deck(&Slide{HasNotes: true, NotesShapes: []*Shape{{Kind: KindGeometry, Box: typeset.Rect{X: 30, Y: 600, Width: 40, Height: 20}, Fill: Fill{Kind: FillSolid, Color: red}}}})
	out := convertBuilt(t, doc, office.Options{Notes: models.NotesAfterSlides})
	if len(out.Pages) != 2 {
		t.Fatalf("%d pages, want the slide and its notes page", len(out.Pages))
	}
	for i, want := range []bool{false, true} {
		if got := hasFill(out.Pages[i].Content, typeset.Color{R: 1, A: 1}); got != want {
			t.Errorf("page %d draws the shape: %v, want %v", i+1, got, want)
		}
	}
}
