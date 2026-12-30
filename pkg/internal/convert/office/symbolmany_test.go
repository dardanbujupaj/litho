package office

import (
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestSymbolCodes_ManyRuns records more runs than most documents hold: the
// glyphs of the last one take the code the source wrote, as the first ones do.
func TestSymbolCodes_ManyRuns(t *testing.T) {
	t.Parallel()
	const runs = 10_000
	codes := NewSymbolCodes()
	for i := range runs {
		codes.record("tick "+strconv.Itoa(i), "a", "✓")
	}
	last := &typeset.Text{Parent: &typeset.StructElem{ActualText: "tick " + strconv.Itoa(runs-1)}}
	last.AddGlyph(0, 0, 0, "✓")
	codes.Restore(&typeset.Page{Content: []typeset.Fragment{last}})
	if got := last.GlyphText(0); got != "a" {
		t.Errorf("the last run's glyph stands for %q, want the code a", got)
	}
}
