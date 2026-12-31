package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_NotesFurniture checks that a notes page repeats the shapes its
// slide states for it, even none, instead of the document's.
func TestConvert_NotesFurniture(t *testing.T) {
	t.Parallel()
	mark := func(c css.Color) []*Shape {
		return []*Shape{{Kind: KindGeometry, Box: typeset.Rect{X: 10, Y: 600, Width: 20, Height: 20}, Fill: Fill{Kind: FillSolid, Color: c}}}
	}
	doc := deck(&Slide{HasNotes: true}, &Slide{HasNotes: true, NotesFurniture: []*Shape{}}, &Slide{HasNotes: true, NotesFurniture: mark(css.Color{B: 1, A: 1})})
	doc.NotesSlideBox, doc.NotesShapes = typeset.Rect{X: 50, Y: 50, Width: 300, Height: 200}, mark(css.Color{R: 1, A: 1})
	out := convertBuilt(t, doc, office.Options{Notes: models.NotesOnly})
	for i, want := range [][2]bool{{true, false}, {false, false}, {false, true}} {
		got := [2]bool{hasFill(out.Pages[i].Content, typeset.Color{R: 1, A: 1}), hasFill(out.Pages[i].Content, typeset.Color{B: 1, A: 1})}
		if got != want {
			t.Errorf("notes page %d draws the document's and its own shapes: %v, want %v", i+1, got, want)
		}
	}
}
