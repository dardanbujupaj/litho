package ooxml

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestParseChartShapes_ReadsAChartNamedManyTimesOnce checks that a chart the
// drawings of a document name again and again is read twice at most, that the
// caller of each reading sets its own fields, and that a chart under another
// theme is read anew.
func TestParseChartShapes_ReadsAChartNamedManyTimesOnce(t *testing.T) {
	t.Parallel()
	const part = "word/charts/chart1.xml"
	files := minimalPackage()
	files[part] = chartXML("", "", `<c:lineChart>`+ser(0, "A", "", "1", "2")+`<c:axId val="1"/><c:axId val="2"/></c:lineChart>`+axes)
	p, err := Open(t.Context(), buildZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	theme := func(c css.Color) *Theme { return &Theme{Colors: map[string]css.Color{"accent1": c}} }
	parse := func(th *Theme) *chart.Chart {
		c, _, err := ParseChartShapes(t.Context(), p, part, th, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	red, blue := css.Color{R: 255, A: 1}, css.Color{B: 255, A: 1}
	first := parse(theme(red))
	second := parse(theme(red))
	read := *p.elements
	second.Title, second.Word = &chart.Title{Text: "mine"}, true
	for range 3 {
		c := parse(theme(red))
		if c.Title != nil || c.Word {
			t.Error("a chart holds what the caller of another reading set")
		}
		if got, want := c.Groups[0].Series[0].Values.Len(), first.Groups[0].Series[0].Values.Len(); got != want {
			t.Errorf("%d values, want %d", got, want)
		}
	}
	if *p.elements != read {
		t.Errorf("%d elements parsed again", *p.elements-read)
	}
	if parse(theme(blue)); *p.elements == read {
		t.Error("the chart under another theme is the one read before")
	}
}
