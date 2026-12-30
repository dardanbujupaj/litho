package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestConvert_HandoutWithoutRoom checks that a handout page too small for the
// slides it holds says that they are left out.
func TestConvert_HandoutWithoutRoom(t *testing.T) {
	for width, want := range map[float64]int{595: 0, 50: 1} {
		doc := deck(&Slide{}, &Slide{})
		doc.HandoutWidth, doc.HandoutHeight = width, 842
		got := 0
		for _, w := range convertBuilt(t, doc, office.Options{Handouts: 2}).Warnings {
			if w.Effect == warn.Omitted {
				got++
			}
		}
		if got != want {
			t.Errorf("a page %g points wide: %d warnings of slides left out, want %d", width, got, want)
		}
	}
}
