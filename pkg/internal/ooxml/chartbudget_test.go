package ooxml

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestParseChart_ChargesTheValuesOfItsData checks that a chart's values
// are charged as its series hold them, not as the elements that state
// them: 255 series each stating 32,000 points and caching one hold 8
// million values, past a budget of 64 MiB, which the elements alone fit.
func TestParseChart_ChargesTheValuesOfItsData(t *testing.T) {
	var sers strings.Builder
	for i := range 255 {
		sers.WriteString(`<c:ser><c:idx val="` + strconv.Itoa(i) + `"/><c:order val="` + strconv.Itoa(i) + `"/><c:val><c:numLit><c:ptCount val="32000"/><c:pt idx="0"><c:v>1</c:v></c:pt></c:numLit></c:val></c:ser>`)
	}
	files := minimalPackage()
	files["word/charts/chart1.xml"] = chartXML("", "", `<c:lineChart><c:grouping val="standard"/>`+sers.String()+`</c:lineChart>`)
	pkg, err := Open(t.Context(), buildZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	if _, err := ParseChart(ctx, pkg, "word/charts/chart1.xml", nil); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("err = %v, want the budget's refusal", err)
	}
	ctx, mem, done = limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	c, err := ParseChart(ctx, pkg, "word/charts/chart1.xml", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.Groups[0].Series); n != 255 {
		t.Fatalf("%d series", n)
	}
	if got, least := mem.Held(), int64(255*32000*chartValueCost); got < least {
		t.Errorf("held %d bytes, want at least %d", got, least)
	}
}

// TestParseChart_RefusesACountBeforeItsValues checks that a count of
// points no element backs is charged before room is made for it: one
// c:ptCount of 16 million is refused by a budget of 64 MiB, whose peak
// stays under it.
func TestParseChart_RefusesACountBeforeItsValues(t *testing.T) {
	files := minimalPackage()
	files["word/charts/chart1.xml"] = chartXML("", "", `<c:lineChart><c:ser><c:idx val="0"/><c:order val="0"/><c:val><c:numLit><c:ptCount val="16000000"/><c:pt idx="0"><c:v>1</c:v></c:pt></c:numLit></c:val></c:ser></c:lineChart>`)
	pkg, err := Open(t.Context(), buildZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	if _, err := ParseChart(ctx, pkg, "word/charts/chart1.xml", nil); limits.Field(err) != "MaxConvertMemoryBytes" || mem.Peak() > 64<<20 {
		t.Errorf("err = %v, peak %d, want the budget's refusal under it", err, mem.Peak())
	}
}

// TestChartFromElement_KeepsWhatAChartHolds checks that a chart keeps every
// series, point and trendline of its file, and that the cache of a whole
// column ends at its last cached point.
func TestChartFromElement_KeepsWhatAChartHolds(t *testing.T) {
	var pts, extra, sers strings.Builder
	for i := range 40_000 {
		pts.WriteString(`<c:pt idx="` + strconv.Itoa(i) + `"><c:v>1</c:v></c:pt>`)
	}
	for range 40 {
		extra.WriteString(`<c:trendline><c:trendlineType val="linear"/></c:trendline>`)
	}
	for range 299 {
		sers.WriteString(`<c:ser><c:val><c:numLit><c:ptCount val="1"/></c:numLit></c:val></c:ser>`)
	}
	ser := func(ref, count string) string {
		return `<c:ser>` + extra.String() + `<c:val><c:numRef><c:f>` + ref + `</c:f><c:numCache><c:ptCount val="` + count + `"/>` + pts.String() + `</c:numCache></c:numRef></c:val></c:ser>`
	}
	for _, tt := range []struct {
		ref, count string
		want       int
	}{
		{"S!$A$1:$A$50000", "50000", 50_000},
		{"S!$A:$A", "1048576", 40_000},
		{"S!$A$2:$A$1048576", "1048575", 40_000},
	} {
		c := readChart(t, chartXML("", "", `<c:lineChart>`+ser(tt.ref, tt.count)+sers.String()+`</c:lineChart>`), false)
		g := c.Groups[0]
		if len(g.Series) != 300 || len(g.Series[0].Values.Values) != tt.want || len(g.Series[0].Trendlines) != 40 {
			t.Errorf("%s: %d series, %d values, %d trendlines, want 300, %d and 40", tt.ref, len(g.Series), len(g.Series[0].Values.Values), len(g.Series[0].Trendlines), tt.want)
		}
	}
}

// TestParseChart_RefusesAPointPastTheMemory checks that a cached point
// whose index asks for more than the budget holds is refused, and not left
// out of its series.
func TestParseChart_RefusesAPointPastTheMemory(t *testing.T) {
	files := minimalPackage()
	files["word/charts/chart1.xml"] = chartXML("", "", `<c:lineChart><c:ser><c:idx val="0"/><c:order val="0"/><c:val><c:numLit><c:ptCount val="2"/><c:pt idx="0"><c:v>1</c:v></c:pt><c:pt idx="16777216"><c:v>2</c:v></c:pt></c:numLit></c:val></c:ser></c:lineChart>`)
	pkg, err := Open(t.Context(), buildZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	ctx, _, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	if _, err := ParseChart(ctx, pkg, "word/charts/chart1.xml", nil); limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("err = %v, want the budget's refusal", err)
	}

	lvl, err := Parse(t.Context(), []byte(`<cx:lvl xmlns:cx="`+NSChartEx+`" ptCount="1"><cx:pt idx="16777216">2</cx:pt></cx:lvl>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, mem, end := limits.WithBudget(t.Context(), models.Limits{})
	defer end()
	(&chartExReader{chartReader: &chartReader{mem: mem}}).levelData(lvl, true, "")
	if limits.Field(mem.Err()) != "MaxConvertMemoryBytes" {
		t.Errorf("err = %v, want the budget's refusal", mem.Err())
	}
}
