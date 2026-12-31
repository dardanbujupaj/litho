package pptx

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/models"
)

// TestNotes_OtherShapes checks that the shapes of a notes slide beside its
// first notes text, its slide picture and its footer placeholders are read for
// its notes page, and not when no notes page prints.
func TestNotes_OtherShapes(t *testing.T) {
	t.Parallel()
	data := zipFiles(t, deckFiles(testDeck{slides: []testSlide{{notes: phShape("Slide", "sldImg", -1, 0, 0, 127000, 127000, "") +
		phShape("Notes", "body", 1, 0, 0, 127000, 127000, para("first")) +
		phShape("Second", "body", 2, 254000, 0, 127000, 127000, para("second")) +
		phShape("Date", "dt", 3, 0, 0, 127000, 127000, para("today")) +
		sp("Box", `<a:prstGeom prst="rect"/>`, "")}}}))
	for _, tc := range []struct {
		opts office.Options
		want []string
	}{{office.Options{}, nil}, {office.Options{Notes: models.NotesOnly}, []string{"Second", "Box"}}} {
		doc, _, warnings, err := load(context.Background(), bytes.NewReader(data), testFonts(t), tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		s := doc.Slides[0]
		if len(s.Notes) != 1 || s.Notes[0].Runs[0].Text != "first" || len(warnings) != 0 {
			t.Errorf("notes %+v, warnings %+v", s.Notes, warnings)
		}
		var got []string
		for _, sh := range s.NotesShapes {
			got = append(got, sh.Name)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("notes mode %v: shapes %q, want %q", tc.opts.Notes, got, tc.want)
		}
	}
}
