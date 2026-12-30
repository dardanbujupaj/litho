package page

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRender_NamesTheRenderPixelLimit pins that a page of more pixels than
// MaxRenderPixels, and one whose nested clips keep more than eight times as many,
// name the field that draws them.
func TestRender_NamesTheRenderPixelLimit(t *testing.T) {
	t.Parallel()
	clips := strings.Repeat("0 0 m 100 0 l 50 100 l h W n q\n", clipBudgetShare+1)
	for name, tc := range map[string]struct {
		content string
		pixels  int64
	}{
		"page":  {"", 100*100 - 1},
		"clips": {clips, 100 * 100},
	} {
		f := fixture{content: tc.content}
		doc, pg := open(t, f.bytes(), models.Limits{MaxRenderPixels: tc.pixels})
		if _, _, err := Render(t.Context(), doc, pg, f.options()); !errors.Is(err, ErrTooLarge) || limits.Field(err) != "MaxRenderPixels" {
			t.Errorf("%s: %v, want ErrTooLarge naming MaxRenderPixels", name, err)
		}
	}
}
