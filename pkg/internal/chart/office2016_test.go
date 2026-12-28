package chart

import (
	"context"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestRender_FlushLabel locks the outside-end label of an Office 2016
// chart against its column's end: its line's bottom is the column's top,
// where another chart keeps labelSpacing between them.
func TestRender_FlushLabel(t *testing.T) {
	for _, flush := range []bool{false, true} {
		c := barChart(10)
		c.Groups[0].Series[0].Labels = Labels{ShowValue: true, Placement: LabelOutsideEnd, Flush: flush, Style: TextStyle{Size: 10}}
		frags := Render(context.Background(), ahem(t), c, chartRect)
		bar := bounds(paths(frags, red)[0])
		var base float64
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok {
				base = tx.Origin.Y
			}
		})
		// Ahem's em is centred on the line, 0.2 of it under the baseline.
		want := bar.Y - (lineHeight(10)-10)/2 - 2
		if !flush {
			want -= labelSpacing
		}
		if math.Abs(base-want) > 0.01 {
			t.Errorf("flush %v: label baseline at %v, want %v over the bar's top %v", flush, base, want, bar.Y)
		}
	}
}

// TestRender_OfficeBarLabelGap stands the data label outside a bar's end
// under OfficeRules a label's inset further from it than labelSpacing
// (officeLabelInsetX beside a bar, officeLabelPadY over a column), and
// moves it by the shares of the chart its layout states.
func TestRender_OfficeBarLabelGap(t *testing.T) {
	for _, across := range []bool{false, true} {
		at := func(lay *LabelLayout) (x, y float64) {
			c := barChart(10)
			c.Rules = OfficeRules
			c.Groups[0].Horizontal = across
			c.Groups[0].Series[0].Labels = Labels{ShowValue: true, Placement: LabelInsideEnd, Layout: lay, Style: TextStyle{Size: 10}}
			frags := Render(context.Background(), ahem(t), c, chartRect)
			bar := bounds(paths(frags, red)[0])
			walk(frags, 0, func(fr typeset.Fragment, _ int) {
				if tx, ok := fr.(*typeset.Text); ok {
					x, y = bar.X+bar.Width-tx.Origin.X-20, tx.Origin.Y-bar.Y
				}
			})
			return x, y
		}
		x, y := at(nil)
		if want := labelSpacing + officeLabelInsetX; across && math.Abs(x-want) > 0.01 {
			t.Errorf("bar: label ends %.2f from the end, want %.2f", x, want)
		}
		// Office's line of Ahem is its em, 0.8 of it over the baseline.
		if want := labelSpacing + officeLabelPadY + 8; !across && math.Abs(y-want) > 0.01 {
			t.Errorf("column: label's baseline %.2f under the top, want %.2f", y, want)
		}
		mx, my := at(&LabelLayout{X: -0.1, Y: 0.05})
		if dx, dy := x-mx, my-y; math.Abs(dx+0.1*chartRect.Width) > 0.01 || math.Abs(dy-0.05*chartRect.Height) > 0.01 {
			t.Errorf("across %v: label moved by (%.2f, %.2f), want (%.2f, %.2f)", across, dx, dy, -0.1*chartRect.Width, 0.05*chartRect.Height)
		}
	}
}

// TestRender_Office2016RightRoom locks the plot area of an Office 2016
// chart at officePad from the chart's right edge, where an Office chart
// keeps officeRightRoom more.
func TestRender_Office2016RightRoom(t *testing.T) {
	grid := typeset.Color{R: 0.25, G: 0.75, B: 0.25, A: 1}
	for _, ex := range []bool{false, true} {
		c := barChart(1, 2)
		c.Rules, c.Office2016 = OfficeRules, ex
		c.Axes[1].MajorGrid = &Stroke{Color: grid, Width: 0.5}
		right := math.Inf(-1)
		walk(Render(context.Background(), ahem(t), c, chartRect), 0, func(fr typeset.Fragment, _ int) {
			if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, grid) {
				b := bounds(p)
				right = math.Max(right, b.X+b.Width)
			}
		})
		want := chartRect.X + chartRect.Width - officePad
		if !ex {
			want -= officeRightRoom
		}
		if math.Abs(right-want) > 1e-6 {
			t.Errorf("Office2016 %v: plot area ends at %v, want %v", ex, right, want)
		}
	}
}
