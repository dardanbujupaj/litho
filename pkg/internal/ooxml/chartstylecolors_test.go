package ooxml

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// manyColorStyle returns a chart style whose last entry is dataPoint and a
// colour style of colors colours, each varied variations times.
func manyColorStyle(t *testing.T, colors, variations int) (*Element, *Element) {
	t.Helper()
	const ns = ` xmlns:cs="http://schemas.microsoft.com/office/drawing/2012/chartStyle" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
	var s, c strings.Builder
	for i := range 100 {
		fmt.Fprintf(&s, "<cs:other%d/>", i)
	}
	for i := range colors {
		fmt.Fprintf(&c, `<a:srgbClr val="%06X"/>`, i)
	}
	return mustParse(t, `<cs:chartStyle`+ns+`>`+s.String()+`<cs:dataPoint/></cs:chartStyle>`),
		mustParse(t, `<cs:colorStyle`+ns+`>`+c.String()+strings.Repeat(`<cs:variation/>`, variations)+`</cs:colorStyle>`)
}

// TestChartStyleKeepsEveryColorAndEntry reads a colour style of more colours,
// and a chart style of more entries, than Office writes: the last ones are
// there as the first ones are.
func TestChartStyleKeepsEveryColorAndEntry(t *testing.T) {
	t.Parallel()
	style, colors := manyColorStyle(t, 1500, 2)
	st := newChartStyle(nil, style, colors, officeTheme)
	if want := (css.Color{G: 5.0 / 255, B: 219.0 / 255, A: 1}); len(st.colors) != 3000 || st.colors[1499] != want {
		t.Errorf("%d colours, the last of the first variation %v; want 3000 and %v", len(st.colors), st.colors[len(st.colors)/2-1], want)
	}
	if st.entries["dataPoint"] == nil {
		t.Error("the dataPoint entry is missing")
	}
}

// TestChartStyleColorsAreCharged reads a colour style whose colours times
// variations pass the conversion's memory: the conversion ends with the limit
// to raise.
func TestChartStyleColorsAreCharged(t *testing.T) {
	t.Parallel()
	style, colors := manyColorStyle(t, 1000, 1000)
	_, mem, end := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer end()
	if st := newChartStyle(mem, style, colors, officeTheme); st != nil {
		t.Errorf("%d colours read past the memory limit", len(st.colors))
	}
	if got := limits.Field(mem.Err()); got != "MaxConvertMemoryBytes" {
		t.Errorf("the conversion ends with %v, want the limit MaxConvertMemoryBytes", mem.Err())
	}
}
