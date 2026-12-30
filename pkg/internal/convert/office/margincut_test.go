package office

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestMarginNotes_WarnsOfWhatItsBoxesLeaveOut checks that a comment longer
// than its box, and comments past the page's end, are warned of, and that
// short ones are not.
func TestMarginNotes_WarnsOfWhatItsBoxesLeaveOut(t *testing.T) {
	const (
		cut  = "the text of a comment past the lines its box holds is not shown"
		past = "comments past the end of their page's column are not shown"
	)
	for name, tc := range map[string]struct {
		text      string
		n         int
		cut, past bool
	}{
		"short":    {text: "word", n: 2},
		"long":     {text: strings.Repeat("word ", 60), n: 1, cut: true},
		"too many": {text: "word", n: 100, past: true},
	} {
		t.Run(name, func(t *testing.T) {
			pg := &typeset.Page{Width: 600, Height: 800}
			for range tc.n {
				pg.Comments = append(pg.Comments, typeset.CommentMark{Comment: &typeset.Comment{Text: tc.text}, At: typeset.Rect{X: 10, Y: 10, Width: 5, Height: 5}, Parent: &typeset.StructElem{Role: "Annot"}})
			}
			m := NewMarginNotes(context.Background(), marginFonts(t), "Liberation Serif", 12)
			if err := m.Page(0, pg); err != nil {
				t.Fatal(err)
			}
			got := map[string]bool{}
			for _, w := range m.Warnings() {
				got[w.Message] = true
			}
			// A box at its least height may cut even one line.
			if got[past] != tc.past || !tc.past && got[cut] != tc.cut {
				t.Errorf("warnings %v, want cut %v, past the end %v", m.Warnings(), tc.cut, tc.past)
			}
		})
	}
}
