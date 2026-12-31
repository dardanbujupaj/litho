package typeset

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// shadedPage returns a page of n rectangles, each filled with a shading of
// its own of kind, of stops stops whose alpha is alpha.
func shadedPage(kind ShadingKind, n, stops int, alpha float64) *Page {
	pg := &Page{Width: 600, Height: 600}
	for i := range n {
		sh := &Shading{Kind: kind, From: Point{X: float64(i)}, To: Point{X: float64(i) + 50, Y: 20}, ToRadius: 10}
		for k := range stops {
			t := float64(k) / float64(stops-1)
			sh.Stops = append(sh.Stops, ColorStop{Offset: t, Color: Color{R: t, G: 0.123456 * t, B: 1 - t, A: alpha}})
		}
		pg.Content = append(pg.Content, rectPath(Rect{X: float64(i % 500), Y: 10, Width: 50, Height: 50}, &Fill{Shading: sh}))
	}
	return pg
}

// TestShadingCostCoversAShading holds what the writer charges for a distinct
// shading to what it holds until the file is written.
func TestShadingCostCoversAShading(t *testing.T) {
	if RaceEnabled {
		t.Skip("the race detector makes the heap hold more than it does in a normal build")
	}
	for _, tc := range []struct {
		scenario string
		kind     ShadingKind
		stops    int
		alpha    float64
	}{
		{"axial shadings of two stops", Axial, 2, 1},
		{"axial shadings", Axial, 16, 1},
		{"translucent axial shadings", Axial, 16, 0.5},
		{"radial shadings", Radial, 16, 1},
		{"conic shadings of two stops", Conic, 2, 1},
		{"conic shadings", Conic, 16, 1},
		{"translucent conic shadings", Conic, 16, 0.5},
	} {
		const n = 2000
		ctx, mem, cancel := limits.WithBudget(context.Background(), models.Limits{})
		w := newDocWriter(ctx, Options{Spool: -1}, Version17, false)
		pg := shadedPage(tc.kind, n, tc.stops, tc.alpha)
		before := liveHeap()
		if err := w.page(ctx, pg, nil); err != nil {
			t.Fatal(err)
		}
		if err := w.spill(ctx); err != nil {
			t.Fatal(err)
		}
		held := liveHeap() - before
		if charged := mem.Held(); held > charged {
			t.Errorf("%s: the writer holds %d bytes a shading, past the %d charged", tc.scenario, held/n, charged/n)
		}
		runtime.KeepAlive(w)
		runtime.KeepAlive(pg)
		cancel()
	}
}

// TestShading_IsRefusedPastTheBudget checks the shadings a document piles up
// stop at the memory budget, with the field to raise.
func TestShading_IsRefusedPastTheBudget(t *testing.T) {
	t.Parallel()
	ctx, _, cancel := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 8 << 20})
	defer cancel()
	w := newDocWriter(ctx, Options{Spool: -1}, Version17, false)
	err := w.page(ctx, shadedPage(Axial, 20, MaxShadingStops, 1), nil)
	if !errors.Is(err, limits.ErrMemoryBudget) || limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("%v, naming %q, want the budget's refusal", err, limits.Field(err))
	}
}
