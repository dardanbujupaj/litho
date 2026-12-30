package pptx

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/models"
)

// TestNotes_FootersOfEachSlide checks that a notes page repeats the slide
// number and footer placeholders of its own notes slide, not those of the
// first one.
func TestNotes_FootersOfEachSlide(t *testing.T) {
	t.Parallel()
	body := phShape("Notes", "body", 1, 0, 0, 127000, 127000, para("n"))
	files := deckFiles(testDeck{slides: []testSlide{
		{notes: body + phShape("Number", "sldNum", 5, 0, 0, 127000, 127000, para("1"))},
		{notes: body},
	}})
	const master = "ppt/notesMasters/notesMaster1.xml"
	files[master] = strings.Replace(files[master], `</p:spTree>`, sp("Rule", `<a:prstGeom prst="rect"/>`, "")+`</p:spTree>`, 1)
	doc, _, _, err := load(context.Background(), bytes.NewReader(zipFiles(t, files)), testFonts(t), office.Options{Notes: models.NotesOnly})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range [][]string{{"Rule", "Number"}, {"Rule"}} {
		if got := shapeNames(doc.Slides[i].NotesFurniture); !slices.Equal(got, want) {
			t.Errorf("slide %d repeats %q on its notes page, want %q", i+1, got, want)
		}
	}
}
