package officefx

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestWarpText_DrawsUnwarpedAlongAPathWithoutLength checks that a text
// of a line whose path has no length, which would scale it to nothing, is
// drawn where it lies.
func TestWarpText_DrawsUnwarpedAlongAPathWithoutLength(t *testing.T) {
	var d shape.DrawingML
	for _, end := range []string{"l", "r", "r"} {
		d.Path(0, 0, shape.FillNorm, true)
		d.Command(shape.CmdMove, "l", "t")
		d.Command(shape.CmdLine, end, "t")
	}
	lanes := shape.WarpLanes(&shape.TextWarp{Custom: d.Custom()}, typeset.Rect{Width: 100, Height: 50})
	m := typeset.Matrix{A: 1, D: 1, E: 3}
	out, _, err := WarpText(context.Background(), []typeset.Fragment{twoGlyphs(10)}, m, &Warp{Lanes: lanes, Fit: true, Block: 50}, &text.Outlines{})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].(*typeset.Group).Transform != m {
		t.Errorf("lanes %d: %d fragments, the first %+v, want the text unwarped", len(lanes), len(out), out[0])
	}
}
