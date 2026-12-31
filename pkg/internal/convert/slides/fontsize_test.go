package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestConvert_CappedFontSize checks that text larger than the text stack
// draws says so, and that a scale that brings it under takes the size the
// document asks for.
func TestConvert_CappedFontSize(t *testing.T) {
	t.Parallel()
	for size, want := range map[float64]bool{1440: false, 2000: true} {
		doc := convertBuilt(t, deck(&Slide{Shapes: []*Shape{box(0, 0, 720, 540, para("A", arial(size)))}}), office.Options{})
		got := false
		for _, w := range doc.Warnings {
			got = got || w.Code == warn.LimitReached && w.Effect == warn.Approximated
		}
		if got != want {
			t.Errorf("text of %v points: warnings %+v, want one: %v", size, doc.Warnings, want)
		}
	}
	if got := scaledSize(1600, 0.5); got != 800 {
		t.Errorf("1600 points at half are set in %v points, want 800", got)
	}
}
