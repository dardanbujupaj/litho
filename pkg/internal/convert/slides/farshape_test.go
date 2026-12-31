package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestShape_FarBox checks that a shape as large as PowerPoint writes one is
// drawn, and that one no box holds is left out with a warning.
func TestShape_FarBox(t *testing.T) {
	t.Parallel()
	red := css.Color{R: 1, A: 1}
	for width, drawn := range map[float64]bool{720: true, 169_000: true, 1e9: false, -10: false} {
		sh := &Shape{Name: "Band", Box: typeset.Rect{Width: width, Height: 10}, Fill: Fill{Kind: FillSolid, Color: red}}
		out := convertBuilt(t, deck(&Slide{Shapes: []*Shape{sh}}), office.Options{})
		warned := false
		for _, w := range out.Warnings {
			warned = warned || w.Effect == warn.Omitted
		}
		if got := hasFill(out.Pages[0].Content, typeset.Color(red)); got != drawn || warned == drawn {
			t.Errorf("a shape %v points wide: drawn %v, warnings %+v, want it drawn: %v", width, got, out.Warnings, drawn)
		}
	}
}
