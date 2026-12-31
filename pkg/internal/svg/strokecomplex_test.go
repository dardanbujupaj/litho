package svg

import (
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/render/stroke"
)

// TestParse_StrokeTooComplex locks that a drawing without a memory budget
// whose gradient stroke has more dashes than an outline holds fails, as it
// does under a budget, instead of losing the stroke.
func TestParse_StrokeTooComplex(t *testing.T) {
	t.Parallel()
	_, err := Parse(t.Context(), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"><linearGradient id="g"><stop stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient>
<path d="M0 0L90 90" stroke="url(#g)" stroke-dasharray="0.0000001"/></svg>`), Options{})
	if !errors.Is(err, stroke.ErrTooComplex) {
		t.Errorf("%v, want %v", err, stroke.ErrTooComplex)
	}
}
