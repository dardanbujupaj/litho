package odf

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestChartFromDocument_SharesTheFormatOfARepeatedPoint checks that the
// points one style formats share its fill, and still count one by one.
func TestChartFromDocument_SharesTheFormatOfARepeatedPoint(t *testing.T) {
	ser := `<chart:series chart:style-name="s1" chart:values-cell-range-address="Sheet1.B2:Sheet1.B3">` +
		`<chart:data-point chart:style-name="dp" chart:repeated="2"/><chart:data-point chart:style-name="dp"/></chart:series>`
	root, err := ParseXML(context.Background(), []byte(chartContent(chartStyles, "bar", "", ser)))
	if err != nil {
		t.Fatal(err)
	}
	c, err := ChartFromDocument(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	pts := c.Groups[0].Series[0].Points
	if len(pts) != 3 || pts[0].Fill == nil {
		t.Fatalf("%d points, the first filled %v", len(pts), pts)
	}
	for i, p := range pts {
		if p.Index != i || p.Fill != pts[0].Fill {
			t.Errorf("point %d has index %d and a fill of its own: %v", i, p.Index, p.Fill != pts[0].Fill)
		}
	}
}

// TestChartFromDocument_FollowsALongChainOfStyles checks that a chart style
// takes a property of its twentieth ancestor, that a chain longer than the
// nesting allowed fails, and that one that comes back to itself ends.
func TestChartFromDocument_FollowsALongChainOfStyles(t *testing.T) {
	const fill = `<style:graphic-properties draw:fill="solid" draw:fill-color="#112233"/>`
	read := func(n int, last string, lim models.Limits) (bool, error) {
		var styles strings.Builder
		for i := range n {
			fmt.Fprintf(&styles, `<style:style style:name="c%d" style:family="chart" style:parent-style-name="c%d"/>`, i, i+1)
		}
		styles.WriteString(last)
		root, err := ParseXML(context.Background(), []byte(chartContent(chartStyles+styles.String(), "bar", "", `<chart:series chart:style-name="c0" chart:values-cell-range-address="Sheet1.B2:Sheet1.B3"/>`)))
		if err != nil {
			t.Fatal(err)
		}
		ctx, _, done := limits.WithBudget(context.Background(), lim)
		defer done()
		c, err := ChartFromDocument(ctx, root, nil)
		if err != nil {
			return false, err
		}
		return c.Groups[0].Series[0].Fill != nil, nil
	}
	if ok, err := read(20, `<style:style style:name="c20" style:family="chart">`+fill+`</style:style>`, models.Limits{}); err != nil || !ok {
		t.Errorf("filled %v, %v, want the ancestor's fill", ok, err)
	}
	_, err := read(60, `<style:style style:name="c60" style:family="chart">`+fill+`</style:style>`, models.Limits{MaxConvertDepth: 30})
	if !errors.Is(err, limits.ErrInputTooLarge) || limits.Field(err) != "MaxConvertDepth" {
		t.Errorf("err = %v, want one that names MaxConvertDepth", err)
	}
	if _, err := read(3, `<style:style style:name="c3" style:family="chart" style:parent-style-name="c1"/>`, models.Limits{MaxConvertDepth: 30}); err != nil {
		t.Errorf("a chain that comes back to itself: %v", err)
	}
}

// TestChartFromDocument_EndsWithItsContext checks that a chart whose
// context ended is not returned half read.
func TestChartFromDocument_EndsWithItsContext(t *testing.T) {
	root, err := ParseXML(context.Background(), []byte(chartContent(chartStyles, "bar", "", `<chart:series chart:style-name="s1"/>`)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ChartFromDocument(ctx, root, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the context's", err)
	}
}
