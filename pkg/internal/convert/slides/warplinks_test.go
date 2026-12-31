package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/shape"
)

// TestWarpText_KeepsTheLinks checks that a hyperlink of a warped text stays
// a link of its page.
func TestWarpText_KeepsTheLinks(t *testing.T) {
	doc := warpDeck(1, &shape.TextWarp{Preset: "textWave1"})
	doc.Slides[0].Shapes[0].Text.Paragraphs[0].Runs[0].Href = "https://example.com/"
	links := convertBuilt(t, doc, office.Options{}).Pages[0].Links
	if len(links) == 0 {
		t.Fatal("no link")
	}
	for _, l := range links {
		if l.URI != "https://example.com/" || !(l.Rect.Width > 0) || !(l.Rect.Height > 0) {
			t.Errorf("link %+v", l)
		}
	}
}
