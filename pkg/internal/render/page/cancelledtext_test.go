package page

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestRenderStopsInText cancels a render at each look it takes at the context:
// no text is left out of a page that returns no error.
func TestRenderStopsInText(t *testing.T) {
	t.Parallel()
	f := fixture{
		page:    "/Resources << /Font << /F 5 0 R >> >>",
		content: "BT /F 20 Tf 10 10 Td (text) Tj ET",
		objs:    []string{"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding 6 0 R >>", "/WinAnsiEncoding"},
	}
	doc, pg := open(t, f.bytes(), models.Limits{})
	opts := f.options()
	opts.Omit = models.RenderAnnotations // they look at the context after the text
	ctx := &countdown{Context: context.Background(), left: 1 << 30}
	whole, _, err := Render(ctx, doc, pg, opts)
	if err != nil {
		t.Fatal(err)
	}
	for n := range 1<<30 - ctx.left {
		doc, pg := open(t, f.bytes(), models.Limits{}) // nothing of it read yet
		c, _, err := Render(&countdown{Context: context.Background(), left: n}, doc, pg, opts)
		if err == nil && !slices.Equal(c.Pix, whole.Pix) {
			t.Errorf("cancelled at look %d: no error and another page", n)
		} else if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled at look %d: %v, want context.Canceled", n, err)
		}
	}
}
