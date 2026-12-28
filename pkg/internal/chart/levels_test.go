package chart

import (
	"context"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// levelChart returns a column chart of four categories in two groups,
// its category axis labelled and drawn, its outer level outer.
func levelChart(inner []string, outer ...string) *Chart {
	c := barChart(1, 2, 3, 4)
	c.Axes[0].Labels = LabelNextTo
	c.Axes[0].Line = &Stroke{Color: blue}
	c.Axes[0].MajorTicks = TickOut
	lv := make([]Value, len(outer))
	for i, s := range outer {
		if s != "" {
			lv[i] = Str(s)
		}
	}
	c.Groups[0].Series[0].Categories = Data{Values: strs(inner...), Cached: true, Levels: [][]Value{lv}}
	return c
}

// labelAt returns the box of the label of frags written text, false when
// none is.
func labelAt(frags []typeset.Fragment, text string) (typeset.Point, bool) {
	var at typeset.Point
	found := false
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if t, ok := fr.(*typeset.Text); ok && !found {
			s := ""
			for gi := range t.Glyphs {
				s += t.GlyphText(gi)
			}
			if s == text {
				at, found = t.Origin, true
			}
		}
	})
	return at, found
}

// TestRender_CategoryLevels locks the labels and lines of categories of
// two levels under LibreOffice's rules: each outer label centred under
// its group a row below the inner labels, and the lines from the axis
// between the categories and between the groups.
func TestRender_CategoryLevels(t *testing.T) {
	c := levelChart([]string{"a", "b", "c", "d"}, "X", "", "Y", "")
	frags := Render(context.Background(), ahem(t), c, chartRect)
	x, okX := labelAt(frags, "X")
	a, okA := labelAt(frags, "a")
	b, okB := labelAt(frags, "b")
	if !okX || !okA || !okB {
		t.Fatalf("labels %v %v %v: %q", okX, okA, okB, texts(frags))
	}
	// Ahem's glyphs are an em wide: X's middle stands between a's and b's.
	if mid := (a.X + b.X) / 2; math.Abs(x.X-mid) > 0.01 {
		t.Errorf("X at %.2f, want centred between a and b at %.2f", x.X, mid)
	}
	if want := a.Y + lineHeight(10); math.Abs(x.Y-want) > 0.01 {
		t.Errorf("X's baseline at %.2f, want a row under a's, %.2f", x.Y, want)
	}
	var lengths []float64
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, blue) {
			if bb := bounds(p); bb.Width == 0 && bb.Height > tickLength+0.01 {
				lengths = append(lengths, bb.Height)
			}
		}
	})
	inner, outer := 0, 0
	for _, l := range lengths {
		switch {
		case math.Abs(l-(tickLength+lineHeight(10))) < 0.01:
			inner++
		case math.Abs(l-(tickLength+2*lineHeight(10))) < 0.01:
			outer++
		}
	}
	if inner != 5 || outer != 3 {
		t.Errorf("lines %v: %d between categories, %d between groups, want 5 and 3", lengths, inner, outer)
	}
}

// TestRender_CategoryLevelsUpright turns the inner labels upright when an
// outer label is wider than its group, and leaves them unturned when
// every label fits.
func TestRender_CategoryLevelsUpright(t *testing.T) {
	turned := func(c *Chart) bool {
		frags := Render(context.Background(), ahem(t), c, chartRect)
		found := false
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if g, ok := fr.(*typeset.Group); ok && g.Transform != (typeset.Matrix{}) {
				found = true
			}
		})
		return found
	}
	if turned(levelChart([]string{"a", "b", "c", "d"}, "X", "", "Y", "")) {
		t.Error("labels that fit turned")
	}
	if !turned(levelChart([]string{"a", "b", "c", "d"}, "XXXXXXXXXXXXXXXXXXXXXXXXX", "", "Y", "")) {
		t.Error("an outer label wider than its group left the inner labels unturned")
	}
}

// levelLines returns the lengths of the vertical lines of frags in the
// colour of levelChart's axis, by the times they are drawn.
func levelLines(frags []typeset.Fragment) map[float64]int {
	out := map[float64]int{}
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, blue) {
			if bb := bounds(p); bb.Width == 0 {
				out[math.Round(bb.Height*100)/100]++
			}
		}
	})
	return out
}

// TestRender_CategoryLevelsOffice locks the rows of Office's rules: each as
// high as its labels with the gap of an axis's labels over them and
// officeLevelPad under them, and lines from the axis past each row.
func TestRender_CategoryLevelsOffice(t *testing.T) {
	c := levelChart([]string{"a", "b", "c", "d"}, "X", "", "Y", "")
	c.Rules = OfficeRules
	frags := Render(context.Background(), ahem(t), c, chartRect)
	x, okX := labelAt(frags, "X")
	a, okA := labelAt(frags, "a")
	b, okB := labelAt(frags, "b")
	if !okX || !okA || !okB {
		t.Fatalf("labels %v %v %v: %q", okX, okA, okB, texts(frags))
	}
	if mid := (a.X + b.X) / 2; math.Abs(x.X-mid) > 0.01 {
		t.Errorf("X at %.2f, want centred between a and b at %.2f", x.X, mid)
	}
	// Ahem's line is an em high.
	row := 10 + 10*officeUnderLabelGap + 10*officeLevelPad
	if math.Abs(x.Y-a.Y-row) > 0.01 {
		t.Errorf("X's baseline %.2f under a's, want a row of %.2f", x.Y-a.Y, row)
	}
	lines := levelLines(frags)
	if one, two := math.Round(row*100)/100, math.Round(2*row*100)/100; lines[one] != 5 || lines[two] != 3 {
		t.Errorf("lines %v, want 5 past a row of %.2f and 3 past two", lines, one)
	}
	c.Axes[0].OneLevel = true
	frags = Render(context.Background(), ahem(t), c, chartRect)
	a, _ = labelAt(frags, "a")
	b, _ = labelAt(frags, "b")
	x, ok := labelAt(frags, "X")
	if !ok || math.Abs(x.X-a.X) > 0.01 || math.Abs(b.Y-a.Y) > 0.01 || math.Abs(x.Y-a.Y-10) > 0.01 {
		t.Errorf("one label: X at %v, %v, want a line under a at %v", x, ok, a)
	}
	if lines := levelLines(frags); len(lines) != 1 || lines[math.Round(tickLength*100)/100] != 5 {
		t.Errorf("one label: lines %v, want the tick marks alone", lines)
	}
}

// TestRender_CategoryLevelsOfficeBeside sets Office's levels beside bars: the
// innermost labels across the page, the outer ones up it in a column of the
// same gaps as a row; and an ellipsis for them in one label.
func TestRender_CategoryLevelsOfficeBeside(t *testing.T) {
	c := levelChart([]string{"a", "b", "c", "d"}, "X", "", "Y", "")
	c.Rules = OfficeRules
	c.Groups[0].Horizontal = true
	frags := Render(context.Background(), ahem(t), c, chartRect)
	a, okA := labelAt(frags, "a")
	b, okB := labelAt(frags, "b")
	turned := 0
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if g, ok := fr.(*typeset.Group); ok && g.Transform != (typeset.Matrix{}) {
			turned++
		}
	})
	if !okA || !okB || math.Abs(a.X-b.X) > 0.01 || a.Y <= b.Y || turned != 2 {
		t.Errorf("a at %v, b at %v, %d turned labels, want a under b and two turned", a, b, turned)
	}
	ends := map[float64]int{}
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, blue) {
			if bb := bounds(p); bb.Height == 0 {
				ends[math.Round(bb.Width*100)/100]++
			}
		}
	})
	// Ahem's letters are an em wide and its line an em high.
	col := 10 + 10*officeSideLabelGap + 10*officeLevelPad
	if one, two := math.Round(col*100)/100, math.Round(2*col*100)/100; ends[one] != 5 || ends[two] != 3 {
		t.Errorf("lines across %v, want 5 past a column of %.2f and 3 past two", ends, one)
	}
	c.Axes[0].OneLevel = true
	frags = Render(context.Background(), ahem(t), c, chartRect)
	if _, ok := labelAt(frags, "a…"); !ok {
		t.Error("one label: no ellipsis for the outer level of a")
	}
	if _, ok := labelAt(frags, "b"); !ok {
		t.Error("one label: b does not stand alone")
	}
}

// TestRender_CategoryLevelsOfficeTurn turns Office's innermost labels
// upright when a word is wider than its category, breaks them between their
// words otherwise, and never for an outer label.
func TestRender_CategoryLevelsOfficeTurn(t *testing.T) {
	turned := func(c *Chart) bool {
		c.Rules = OfficeRules
		found := false
		walk(Render(context.Background(), ahem(t), c, chartRect), 0, func(fr typeset.Fragment, _ int) {
			if g, ok := fr.(*typeset.Group); ok && g.Transform != (typeset.Matrix{}) {
				found = true
			}
		})
		return found
	}
	long := strings.Repeat("X", 25)
	if turned(levelChart([]string{"aaaa aaaa aaaa", "b", "c", "d"}, "X", "", "Y", "")) {
		t.Error("a label that breaks between its words turned")
	}
	if turned(levelChart([]string{"a", "b", "c", "d"}, long, "", "Y", "")) {
		t.Error("an outer label wider than its group turned the inner labels")
	}
	if !turned(levelChart([]string{strings.Repeat("a", 12), "b", "c", "d"}, "X", "", "Y", "")) {
		t.Error("a word wider than its category left its label unturned")
	}
}

// TestRender_CategoryLevelsOfficeCrowded thins upright labels that overlap,
// and lets the label of a narrow group take a line's height a category.
func TestRender_CategoryLevelsOfficeCrowded(t *testing.T) {
	const n = 80
	vals := make([]float64, n)
	inner, outer := make([]string, n), make([]Value, n)
	for i := range n {
		vals[i], inner[i] = 1, "aaaa"
		if i%2 == 0 {
			outer[i] = Str("XY")
		}
	}
	c := levelChart(inner)
	c.Rules = OfficeRules
	c.Groups[0].Series[0].Values = Data{Values: nums(vals...), Cached: true}
	c.Groups[0].Series[0].Categories.Levels = [][]Value{outer}
	got := map[string]int{}
	for _, s := range texts(Render(context.Background(), ahem(t), c, chartRect)) {
		got[s]++
	}
	// The slots are some 4.6 pt wide and the lines 10 pt high.
	if got["aaaa"] < n/4 || got["aaaa"] > n/2 {
		t.Errorf("%d of %d upright labels, want every third", got["aaaa"], n)
	}
	if got["XY"] != n/2 {
		t.Errorf("%d outer labels whole, want %d: %v", got["XY"], n/2, got)
	}
}

// TestRender_CategoryLevelsWithoutRoom labels the innermost level alone
// when the rows of every level leave no plot area.
func TestRender_CategoryLevelsWithoutRoom(t *testing.T) {
	c := levelChart([]string{"a", "b", "c", "d"}, "X", "", "Y", "")
	c.Rules = OfficeRules
	outer := c.Groups[0].Series[0].Categories.Levels[0]
	for range 12 {
		c.Groups[0].Series[0].Categories.Levels = append(c.Groups[0].Series[0].Categories.Levels, outer)
	}
	frags := Render(context.Background(), ahem(t), c, chartRect)
	if _, ok := labelAt(frags, "X"); ok {
		t.Error("an outer level is labelled over the plot area")
	}
	if a, ok := labelAt(frags, "a"); !ok || a.Y > chartRect.Y+chartRect.Height {
		t.Errorf("the innermost labels stand at %v, %v, want inside the chart", a, ok)
	}
}

// TestRender_CategoryLevelsShorterThanTheValues draws a chart of more values
// than categories, and one whose outer level is shorter than its inner one:
// the points past the categories are numbered.
func TestRender_CategoryLevelsShorterThanTheValues(t *testing.T) {
	for _, rules := range []Rules{OfficeRules, LibreOfficeRules} {
		c := levelChart([]string{"a", "b", "c", "d"}, "X", "", "Y", "")
		c.Rules = rules
		s := c.Groups[0].Series[0]
		s.Values.Values = append(s.Values.Values, Num(3), Num(4))
		s.Categories.Levels[0] = s.Categories.Levels[0][:3]
		frags := Render(context.Background(), ahem(t), c, chartRect)
		for _, want := range []string{"a", "d", "5", "6", "X", "Y"} {
			if _, ok := labelAt(frags, want); !ok {
				t.Errorf("rules %v: no label %q", rules, want)
			}
		}
	}
}

// TestLevelsFromCells reads categories of several levels from the cells
// their range names, the levels down the columns of a range of a category
// a row, across the rows of one of a category a column, and keeps the
// cache when the cells do not match it.
func TestLevelsFromCells(t *testing.T) {
	grids := map[string][][]Value{
		"down":   {{Str("2011"), Str("a")}, {{}, Str("b")}, {Str("2012"), Num(3)}},
		"across": {{Str("2011"), {}, Str("2012")}, {Str("a"), Str("b"), Num(3)}},
		"short":  {{Str("2011"), Str("a")}},
	}
	c := &Chart{CellGrid: func(ref string) [][]Value { return grids[ref] }}
	for _, ref := range []string{"down", "across"} {
		d := c.levelsFromCells(Data{Ref: ref, Values: strs("x", "y", "z"), Levels: [][]Value{make([]Value, 3)}})
		if want := []Value{Str("a"), Str("b"), Num(3)}; !reflect.DeepEqual(d.Values, want) {
			t.Errorf("%s: inner = %+v", ref, d.Values)
		}
		if want := [][]Value{{Str("2011"), {}, Str("2012")}}; !reflect.DeepEqual(d.Levels, want) {
			t.Errorf("%s: levels = %+v", ref, d.Levels)
		}
	}
	if d := c.levelsFromCells(Data{Ref: "short", Values: strs("x", "y", "z")}); d.Values[0] != Str("x") {
		t.Errorf("a grid of another size replaced the cache: %+v", d)
	}
}
