package slides

import (
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestConvert_TextBodyOfAnyHeight checks that a text body taller than several
// of the largest pages prints: its first lines from the top of its box, its
// last ones at the bottom of a box it is anchored to.
func TestConvert_TextBodyOfAnyHeight(t *testing.T) {
	t.Parallel()
	const n = 400
	paras := make([]Paragraph, n)
	for i := range paras {
		paras[i] = para(fmt.Sprintf("Line%d", i), arial(96))
	}
	for anchor, tc := range map[Anchor]struct {
		shown string
		y     float64
	}{
		AnchorTop:    {"Line0", 0},
		AnchorBottom: {fmt.Sprintf("Line%d", n-1), 300},
	} {
		s := box(20, 0, 600, 400, paras...)
		s.Text.Anchor = anchor
		doc := convert(t, deck(&Slide{Shapes: []*Shape{s}}), office.Options{})
		if len(doc.Warnings) != 0 {
			t.Errorf("anchor %v: warnings %+v", anchor, doc.Warnings)
		}
		if r := find(t, doc.Pages[0], tc.shown); r.y < tc.y || r.y > 400 {
			t.Errorf("anchor %v: %s at %v, want it on the box", anchor, tc.shown, r.y)
		}
	}
}
