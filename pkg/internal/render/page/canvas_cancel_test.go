package page

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestCanvasCancelled pins that converting a page to sRGB under a cancelled
// context reports the cancellation, not a page past the render pixel budget.
func TestCanvasCancelled(t *testing.T) {
	t.Parallel()
	for _, space := range []string{"DeviceGray", "DeviceCMYK"} {
		f := fixture{page: "/Group << /S /Transparency /CS /" + space + " >>", content: "0 0 9 9 re f"}
		doc, pg := open(t, f.bytes(), models.Limits{})
		opts := f.options()
		opts.GroupSpace = true
		res, _, err := RenderGroup(t.Context(), doc, pg, opts)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := res.Canvas(ctx); !errors.Is(err, context.Canceled) || errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v, want the cancellation alone", space, err)
		}
	}
}
