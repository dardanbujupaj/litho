package chart

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRender_ResolvesARangeOnce checks that a range is read from the
// document once a drawing, however many labels, colors and passes of the
// layout ask for its values.
func TestRender_ResolvesARangeOnce(t *testing.T) {
	c := barChart(1)
	s := c.Groups[0].Series[0]
	s.Values = Data{Ref: "values"}
	s.Labels = Labels{ShowValue: true, Style: TextStyle{Size: 10, Color: typeset.Black}}
	reads := 0
	c.Resolver = func(string) []Value {
		reads++
		return nums(1, 2, 3, 4)
	}
	if got := paths(Render(context.Background(), ahem(t), c, chartRect), red); len(got) != 4 {
		t.Fatalf("%d bars, want 4", len(got))
	}
	// The hidden series are looked for before the drawing starts.
	if reads > 2 {
		t.Errorf("the range was read %d times", reads)
	}
}

// TestRender_ChargesTheStackedValues checks that many short series beside a
// long one, which plot as many values each as the longest holds, are
// refused past the budget and draw nothing, whatever the kind.
func TestRender_ChargesTheStackedValues(t *testing.T) {
	view := View3D{RotX: 15, RotY: 20, RightAngle: true}
	for name, g := range map[string]*Group{
		"bar":       {Kind: Bar},
		"line":      {Kind: Line, UpDown: &UpDownBars{GapWidth: 150}},
		"area":      {Kind: Area, Grouping: Stacked},
		"radar":     {Kind: Radar},
		"funnel":    {Kind: Funnel},
		"waterfall": {Kind: Waterfall},
		"3-D bar":   {Kind: Bar, ThreeD: true},
	} {
		g.XAxis, g.YAxis = 0, 1
		for range 50 {
			g.Series = append(g.Series, &Series{Values: Data{Values: nums(1), Cached: true}, Fill: &Paint{Color: red}, Connector: &Stroke{Color: red, Width: 1}})
		}
		g.Series[0].Values.Values = make([]Value, 40_000)
		c := &Chart{Axes: plainAxes(), Rules: OfficeRules, Groups: []*Group{g}}
		if g.ThreeD {
			c.View3D = &view
		}
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 8 << 20})
		Render(ctx, ahem(t), c, chartRect)
		if err := mem.Err(); !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("%s: budget %v, want its refusal", name, err)
		}
		done()
	}
}

// TestRender_DrawsAnAxisWithoutATick checks that a value axis whose fixed
// unit has no multiple between its fixed ends is drawn without labels.
func TestRender_DrawsAnAxisWithoutATick(t *testing.T) {
	for _, unit := range []float64{10, 1e300} {
		c := barChart(1, 2)
		c.Rules = OfficeRules
		y := c.Axes[1]
		y.Labels, y.Min, y.Max, y.MajorUnit = LabelNextTo, 1, 2, unit
		y.Style = TextStyle{Size: 10, Color: typeset.Black}
		if got := paths(Render(context.Background(), ahem(t), c, chartRect), red); len(got) == 0 {
			t.Errorf("unit %v: no bar", unit)
		}
	}
}

// TestTickPositions_CountFromTheFirstCategory checks that the tick marks
// of a reversed category axis that skips some keep the ones the axis has
// the other way round.
func TestTickPositions_CountFromTheFirstCategory(t *testing.T) {
	d := &dim{category: true, between: true, n: 5, ax: &Axis{Reverse: true, TickSkip: 2}}
	got := d.tickPositions()
	want := []float64{0.2, 0.6, 1}
	if !slices.EqualFunc(got, want, func(a, b float64) bool { return math.Abs(a-b) < 1e-12 }) {
		t.Errorf("ticks at %v, want %v", got, want)
	}
}

// TestLogScale_TakesTheAutomaticUnitForATinyOne checks that a fixed unit
// that would mark the axis thousands of times gives way to the automatic
// one.
func TestLogScale_TakesTheAutomaticUnitForATinyOne(t *testing.T) {
	nan := math.NaN()
	if sc := logScale(scale{log: 10}, 1, 1e9, nan, nan, 1.0001); sc.major != 1 {
		t.Errorf("a tick every %v decades, want 1", sc.major)
	}
	if sc := logScale(scale{log: 10}, 1, 1e9, nan, nan, 100); sc.major != 2 {
		t.Errorf("a tick every %v decades, want the 2 the unit states", sc.major)
	}
}

// TestTimeAxis_CountsPastThreeCenturies checks the serial day of dates a
// [time.Duration] from the epoch cannot reach.
func TestTimeAxis_CountsPastThreeCenturies(t *testing.T) {
	axis := &timeAxis{base: TimeYears, first: 45292} // 1 January 2024
	d := serialDate(axis.serialOf(400))
	if want := time.Date(2424, 1, 1, 0, 0, 0, 0, time.UTC); !d.Equal(want) {
		t.Errorf("400 years after 2024 is %v, want %v", d, want)
	}
}

// TestOfficeHistogram_KeepsTheCount checks that a histogram has the number
// of bins the file states, whatever the rounding of the width they get.
func TestOfficeHistogram_KeepsTheCount(t *testing.T) {
	for _, hi := range []float64{0.3, 0.7, 1, 1.1, 7, 100} {
		for n := 1; n <= 120; n++ {
			if labels, _ := officeHistogram([]float64{0, hi / 3, hi}, Binning{Count: n}); len(labels) != n {
				t.Errorf("%d bins to %v, want %d", len(labels), hi, n)
			}
		}
	}
}

// TestRender_HierarchyOfExtremeValues checks that a sunburst and a treemap
// of values at both ends of the float range draw finite shapes.
func TestRender_HierarchyOfExtremeValues(t *testing.T) {
	for _, kind := range []Kind{Sunburst, Treemap} {
		c := &Chart{Rules: OfficeRules, Groups: []*Group{{Kind: kind, Series: []*Series{{
			Categories: Data{Values: strs("a", "b", "c", "d"), Cached: true},
			Values:     Data{Values: nums(8e307, 5e307, 1e-300, 1e-300), Cached: true},
			Fill:       &Paint{Color: red},
			Hierarchy:  &Hierarchy{},
		}}}}}
		drawn := paths(Render(context.Background(), ahem(t), c, chartRect), red)
		if len(drawn) < 2 {
			t.Errorf("%v: %d shapes, want those of the two large values", kind, len(drawn))
		}
		for _, p := range drawn {
			if b := bounds(p); !(b.X >= -1) || !(b.Width <= chartRect.Width+1) || !(b.Height <= chartRect.Height+1) {
				t.Errorf("%v: a shape at %v, outside the chart", kind, b)
			}
		}
	}
}

// TestSampled_SharesTheCategoriesOfAGroup checks that the boxes of a series
// that lacks the group's first category stand over their own.
func TestSampled_SharesTheCategoriesOfAGroup(t *testing.T) {
	series := func(cats []Value, vals ...float64) *Series {
		return &Series{Categories: Data{Values: cats, Cached: true}, Values: Data{Values: nums(vals...), Cached: true}}
	}
	c := boxed(&Chart{Groups: []*Group{{Kind: BoxWhisker, Series: []*Series{
		series(strs("a", "a", "b"), 1, 3, 9),
		series(strs("b", "b"), 4, 6),
	}}}})
	second := c.Groups[0].Series[1]
	if len(second.samples) != 2 || len(second.samples[0]) != 0 || !slices.Equal(second.samples[1], []float64{4, 6}) {
		t.Errorf("samples %v, want none of a and both of b", second.samples)
	}
	if _, ok := second.Values.number(0); ok {
		t.Errorf("a median for the category without a value")
	}
	if v, ok := second.Values.number(1); !ok || v != 5 {
		t.Errorf("median %v, want 5", v)
	}
}

// TestRender_SurfaceOfUnequalSeries checks that many short series beside a
// long one draw the cells they share without a grid as long as the longest
// for each.
func TestRender_SurfaceOfUnequalSeries(t *testing.T) {
	c := &Chart{Rules: OfficeRules, View3D: &View3D{RotX: 15, RotY: 20, Perspective: 30}, Axes: plainAxes(), Groups: []*Group{{Kind: Surface, Rows: true, XAxis: 0, YAxis: 1, ZAxis: 2,
		Bands: []Frame{{Fill: &Paint{Color: red}}, {Fill: &Paint{Color: blue}}}}}}
	nan := math.NaN()
	c.Axes = append(c.Axes, &Axis{Kind: SeriesAxis, Labels: LabelNone, Min: nan, Max: nan, MajorUnit: nan, MinorUnit: nan})
	g := c.Groups[0]
	for i := range 40 {
		g.Series = append(g.Series, &Series{Values: Data{Values: nums(float64(i), float64(i+1)), Cached: true}})
	}
	g.Series[0].Values.Values = append(g.Series[0].Values.Values, make([]Value, 100_000)...)
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 24 << 20})
	defer done()
	frags := Render(ctx, ahem(t), c, chartRect)
	if err := mem.Err(); err != nil || len(paths(frags, red))+len(paths(frags, blue)) == 0 {
		t.Errorf("%v, %d fragments, want the surface within the budget", err, len(frags))
	}
}

// TestRender_LeaderArrowHasStraightSides checks the arrowhead of a moved
// label's leader line, a triangle.
func TestRender_LeaderArrowHasStraightSides(t *testing.T) {
	c := barChart(1)
	c.Rules = OfficeRules
	c.Groups[0] = &Group{Kind: Line, XAxis: 0, YAxis: 1, Series: []*Series{{
		Values: Data{Values: nums(1, 3), Cached: true}, Border: &Stroke{Color: red, Width: 1},
		Points: []Point{{HasLabels: true, Labels: Labels{ShowValue: true, Style: TextStyle{Size: 10, Color: typeset.Black},
			Layout: &LabelLayout{X: 0.1, Y: 0.1}, PointLeaders: true, LeaderLine: &Stroke{Color: blue, Width: 1.5}, LeaderArrow: true}}},
	}}}
	heads := paths(Render(context.Background(), ahem(t), c, chartRect), blue)
	if len(heads) != 1 {
		t.Fatalf("%d arrowheads, want 1", len(heads))
	}
	for _, op := range heads[0].Ops {
		if op.Kind == typeset.CurveTo {
			t.Errorf("the arrowhead has a curved side")
		}
	}
}

// TestRender_UpDownBarsOnADateAxis checks that up-down bars between dates
// days apart are as wide as a day leaves them, as columns are, not as the
// number of dates does.
func TestRender_UpDownBarsOnADateAxis(t *testing.T) {
	c := timeChart(45292, 45293, 45311) // twenty days
	c.Axes[0].Labels, c.Axes[1].Labels = LabelNone, LabelNone
	g := c.Groups[0]
	g.UpDown = &UpDownBars{Up: Frame{Fill: &Paint{Color: red}}, Down: Frame{Fill: &Paint{Color: red}}}
	last := *g.Series[0]
	last.Values = Data{Values: nums(5, 6, 7), Cached: true}
	g.Series = append(g.Series, &last)
	bars := paths(Render(context.Background(), ahem(t), c, chartRect), red)
	if len(bars) != 3 {
		t.Fatalf("%d bars, want 3", len(bars))
	}
	if a, b := bounds(bars[0]), bounds(bars[1]); math.Abs(a.Width-(b.X-a.X)) > 0.01 {
		t.Errorf("a bar %v wide over a day of %v", a.Width, b.X-a.X)
	}
}

// TestArc_IsBounded checks that an arc over an angle that is not finite is a
// handful of curves, not one without end.
func TestArc_IsBounded(t *testing.T) {
	for _, end := range []float64{math.Inf(1), math.Inf(-1), math.NaN(), 1e300} {
		if ops := arc(nil, 0, 0, 1, 0, end); len(ops) > maxArcPieces {
			t.Errorf("an arc to %v of %d curves", end, len(ops))
		}
	}
	if ops := arc(nil, 0, 0, 1, 0, 2*math.Pi); len(ops) != 4 {
		t.Errorf("a circle of %d curves, want 4", len(ops))
	}
}
