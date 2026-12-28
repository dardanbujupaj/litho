package chart

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// manyPoints is how many points the tests of long series plot.
const manyPoints = 32_000

// TestRender_ChargesItsDrawing checks that a chart's drawing is charged
// to the budget while it is drawn: a scatter series of 32,000 starred
// points with error bars both ways draws about 110 MB, which a budget of
// 4 MiB refuses before the drawing holds more than it; a drawing the
// budget fits gives its charge back once drawn.
func TestRender_ChargesItsDrawing(t *testing.T) {
	vals := make([]Value, manyPoints)
	for i := range vals {
		vals[i] = Num(float64(i%97) + 1)
	}
	bars := func(x bool) ErrorBars {
		return ErrorBars{X: x, Kind: ErrorFixed, Plus: 1, Minus: 1, Up: true, Down: true, Line: &Stroke{Color: red, Width: 1}}
	}
	axes := plainAxes()
	axes[0].Kind, axes[0].BetweenCategories = ValueAxis, false
	c := &Chart{Axes: axes, Rules: OfficeRules, Groups: []*Group{{Kind: Scatter, XAxis: 0, YAxis: 1, Series: []*Series{{
		Name: "R", Categories: Data{Values: vals, Cached: true}, Values: Data{Values: vals, Cached: true},
		Border: &Stroke{Color: red, Width: 1}, Marker: Marker{Symbol: MarkerOfficeStar, Size: 7},
		ErrorBars: []ErrorBars{bars(false), bars(true)},
	}}}}}
	r := typeset.Rect{Width: 500, Height: 300}

	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
	defer done()
	frags := Render(ctx, ahem(t), c, r)
	if !errors.Is(mem.Err(), limits.ErrMemoryBudget) {
		t.Errorf("budget %v, want its refusal", mem.Err())
	}
	if got := typeset.ContentCost(frags); got > 4<<20+1<<10 {
		t.Errorf("the refused drawing holds %d bytes, past the budget", got)
	}

	ctx, mem, done = limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	if frags := Render(ctx, ahem(t), c, r); len(frags) == 0 || mem.Err() != nil {
		t.Fatalf("%d fragments, budget %v", len(frags), mem.Err())
	}
	if mem.Held() != 0 || mem.Peak() < 100<<20 {
		t.Errorf("held %d after drawing, peak %d; want 0 and the drawing's 100 MB or more", mem.Held(), mem.Peak())
	}
}

// TestRender_LaysOutNoLabelAnotherCovers checks that an axis of far more
// categories than its labels fit lays out maxLabelsPerPoint of them a
// point, so a small chart of 20,000 columns fits a budget its labels alone
// would pass, and still labels its axis from the first category.
func TestRender_LaysOutNoLabelAnotherCovers(t *testing.T) {
	vals := make([]float64, 20_000)
	for i := range vals {
		vals[i] = float64(i%97 + 1)
	}
	for name, rules := range map[string]Rules{"LibreOffice": 0, "Office": OfficeRules} {
		c := barChart(vals...)
		c.Rules = rules
		c.Axes[0].Labels = LabelNextTo
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 40 << 20})
		small := chartRect
		small.Width /= 8
		got := texts(Render(ctx, ahem(t), c, small))
		if err := mem.Err(); err != nil || !slices.Contains(got, "1") {
			t.Errorf("%s: %v, texts %.200q, want the first category labelled within the budget", name, err, got)
		}
		done()
	}
}
