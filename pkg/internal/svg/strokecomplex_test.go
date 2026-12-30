package svg

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestDraw_StrokeTooComplex locks the warning of a gradient stroke whose
// dashes are more than an outline holds.
func TestDraw_StrokeTooComplex(t *testing.T) {
	d := parse(t, `<svg width="100" height="100"><linearGradient id="g"><stop stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient>
<path d="M0 0L90 90" stroke="url(#g)" stroke-dasharray="0.0000001"/></svg>`)
	d.Draw(t.Context(), typeset.Rect{Width: 75, Height: 75})
	for _, w := range d.Warnings() {
		if w.Code == warn.LimitReached && w.Effect == warn.Omitted && strings.Contains(w.Message, "a stroke painted with a gradient or a pattern was left out") {
			return
		}
	}
	t.Errorf("warnings %v, want one of the stroke left out", d.Warnings())
}
