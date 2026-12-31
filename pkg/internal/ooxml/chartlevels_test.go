package ooxml

import (
	"strings"
	"testing"
)

// TestChartFromElement_LevelsWithoutCount reads category levels whose cache
// states no point count.
func TestChartFromElement_LevelsWithoutCount(t *testing.T) {
	t.Parallel()
	s := ser(0, "A", "", "1", "2")
	from, to := strings.Index(s, "<c:cat>"), strings.Index(s, "<c:val>")
	s = s[:from] + `<c:cat><c:multiLvlStrRef><c:multiLvlStrCache>` +
		`<c:lvl><c:pt idx="0"><c:v>a</c:v></c:pt><c:pt idx="1"><c:v>b</c:v></c:pt></c:lvl>` +
		`<c:lvl><c:pt idx="0"><c:v>X</c:v></c:pt></c:lvl>` +
		`</c:multiLvlStrCache></c:multiLvlStrRef></c:cat>` + s[to:]
	c := readChart(t, chartXML("", "", `<c:barChart>`+s+`<c:axId val="1"/><c:axId val="2"/></c:barChart>`+axes), false)
	got := c.Groups[0].Series[0].Categories
	if len(got.Values) != 2 || got.Values[1].Text != "b" || len(got.Levels) != 1 || got.Levels[0][0].Text != "X" {
		t.Errorf("categories %+v", got)
	}
}
