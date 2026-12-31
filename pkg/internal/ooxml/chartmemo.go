package ooxml

import (
	"maps"
	"reflect"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/chart"
)

// chartMemo keeps what the charts of a package have in common, read once
// for all of them, and the charts the package's drawings name more than
// once.
type chartMemo struct {
	// theme is the document's ([documentTheme]), nil until it is read, and
	// mso2007 what [isMSO2007] says, nil until it is asked. names are the
	// workbook's defined names, read once named is set.
	theme   *Theme
	mso2007 *bool
	names   map[string]string
	named   bool
	// asked holds the charts read once, which are not kept: a chart its
	// document names once would stay in memory for nothing.
	asked map[chartKey]bool
	read  map[chartKey][]keptChart
}

// chartKey names how a chart part is read: by [ParseChartEx] or not, and
// with a loader for its pictures or not.
type chartKey struct {
	part         string
	ex, pictures bool
}

// keptChart is a chart part as read under theme, and the drawing part of its
// shapes.
type keptChart struct {
	theme  *Theme
	chart  *chart.Chart
	shapes string
}

// find returns the chart of k read under theme, a copy that shares all but
// its own fields with the others, false for one the memo does not keep.
func (m *chartMemo) find(k chartKey, theme *Theme) (*chart.Chart, string, bool) {
	for _, r := range m.read[k] {
		if r.theme.equal(theme) {
			return shareChart(r.chart), r.shapes, true
		}
	}
	return nil, "", false
}

// keep keeps the chart c of k read under theme from its second reading on,
// and returns c, or the copy the caller takes in its place.
func (m *chartMemo) keep(k chartKey, theme *Theme, c *chart.Chart, shapes string) *chart.Chart {
	if !m.asked[k] {
		if m.asked == nil {
			m.asked, m.read = map[chartKey]bool{}, map[chartKey][]keptChart{}
		}
		m.asked[k] = true
		return c
	}
	m.read[k] = append(m.read[k], keptChart{theme: theme, chart: c, shapes: shapes})
	return shareChart(c)
}

// shareChart returns a copy of c for a caller that sets its fields: what they
// point at is shared, and nothing changes it.
func shareChart(c *chart.Chart) *chart.Chart {
	out := *c
	out.Warnings = slices.Clip(out.Warnings)
	return &out
}

// equal reports whether t and o give a chart the same colours, fonts and
// lines, nil, for the document's theme, only as nil does.
func (t *Theme) equal(o *Theme) bool {
	if t == o {
		return true
	}
	if t == nil || o == nil {
		return false
	}
	return maps.Equal(t.Colors, o.Colors) && maps.Equal(t.ColorMap, o.ColorMap) &&
		reflect.DeepEqual(t.Major, o.Major) && reflect.DeepEqual(t.Minor, o.Minor) &&
		slices.Equal(t.EffectStyles, o.EffectStyles) && slices.Equal(t.LineStyles, o.LineStyles) && slices.Equal(t.FillStyles, o.FillStyles)
}
