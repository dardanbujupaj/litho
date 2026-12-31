package officefx

import (
	"errors"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestWarpText_TakesItsShareOfTheMemoryLimit checks that a long text is
// warped whole within half of the memory the conversion may hold, whatever
// else it holds, is drawn unwarped past it with a warning that names the
// limit, and leaves nothing charged either way: in an envelope and on a path.
func TestWarpText_TakesItsShareOfTheMemoryLimit(t *testing.T) {
	const glyphs = 5000
	run := twoGlyphs(10)
	run.DropGlyphs()
	for i := range glyphs {
		run.AddGlyph(1, 6*float64(i), 0, "a")
	}
	box := typeset.Rect{Width: 1000, Height: 50}
	for _, tc := range []struct {
		name  string
		ys    []string
		limit int64
		warps bool
	}{
		{"envelope", []string{"t", "b"}, 1 << 30, true},
		{"envelope past its share", []string{"t", "b"}, 1 << 20, false},
		{"path", []string{"vc"}, 1 << 30, true},
		{"path past its share", []string{"vc"}, 1 << 20, false},
	} {
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: tc.limit})
		if err := mem.Charge(tc.limit/2, "the rest of the document"); err != nil {
			t.Fatal(err)
		}
		before := mem.Held()
		_, notes, err := WarpText(ctx, []typeset.Fragment{run}, typeset.Identity, &Warp{Lanes: lanesOf(box, tc.ys...), Fit: true}, &text.Outlines{})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if warped := notes.Unwarped == ""; warped != tc.warps {
			t.Errorf("%s: warped %v, want %v: %q", tc.name, warped, tc.warps, notes.Unwarped)
		}
		if !tc.warps && !strings.Contains(notes.Unwarped, "MaxConvertMemoryBytes") {
			t.Errorf("%s: the warning %q does not name the limit", tc.name, notes.Unwarped)
		}
		if got := mem.Held(); got != before {
			t.Errorf("%s: %d bytes held after the warp, %d before", tc.name, got, before)
		}
		done()
	}
}

// TestWarpText_StrictFailsPastTheMemoryLimit checks that a conversion that
// lowers nothing it writes fails for a warp it cannot hold.
func TestWarpText_StrictFailsPastTheMemoryLimit(t *testing.T) {
	run := twoGlyphs(10)
	for i := range 5000 {
		run.AddGlyph(1, 6*float64(i), 0, "a")
	}
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	mem.SetStrict()
	_, _, err := WarpText(ctx, []typeset.Fragment{run}, typeset.Identity, &Warp{Lanes: lanesOf(typeset.Rect{Width: 1000, Height: 50}, "t", "b")}, &text.Outlines{})
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("error %v, want the budget's refusal", err)
	}
}

// TestLaneText_CellIsTheNearest checks the glyph found for a mark against a
// look at every glyph, on lines whose glyphs overlap, leave gaps and hold
// marks without an advance.
func TestLaneText_CellIsTheNearest(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		var lt laneText
		baseline := 0.0
		for range 1 + r.IntN(5) {
			baseline += 1 + 20*r.Float64()
			l := cellLine{baseline: baseline}
			x, reach := 0.0, math.Inf(-1)
			for range 1 + r.IntN(8) {
				x += 8 * r.Float64()
				c := glyphCell{x0: x, x1: x + float64(r.IntN(3))*5*r.Float64()}
				reach = max(reach, c.x1)
				c.reach = reach
				l.cells = append(l.cells, c)
			}
			lt.cells = append(lt.cells, l)
		}
		for range 50 {
			x, y := 80*r.Float64()-10, 120*r.Float64()-10
			var want *glyphCell
			least := math.Inf(1)
			for i := range lt.cells {
				for k := range lt.cells[i].cells {
					c := &lt.cells[i].cells[k]
					if d := math.Hypot(max(c.x0-x, x-c.x1, 0), y-lt.cells[i].baseline); d < least {
						want, least = c, d
					}
				}
			}
			if got := lt.cell(x, y); got != want {
				t.Fatalf("at %v, %v: glyph %+v, want %+v of %+v", x, y, got, want, lt.cells)
			}
		}
	}
	if (&laneText{}).cell(0, 0) != nil {
		t.Error("a lane without glyphs gives one")
	}
}
