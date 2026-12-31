package odf

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestGradient_Paint locks the paint of each style of gradient: where its
// stops and its border lie, its direction, its centre, and what is said of one
// drawn as another kind.
func TestGradient_Paint(t *testing.T) {
	t.Parallel()
	red, green, blue := typeset.Color{R: 1, A: 0.5}, typeset.Color{G: 1, A: 0.5}, typeset.Color{B: 1, A: 0.5}
	three := []GradientStop{{0, Color{R: 255}}, {0.25, Color{G: 255}}, {1, Color{B: 255}}}
	inward := []typeset.ColorStop{{Offset: 0, Color: blue}, {Offset: 0.375, Color: green}, {Offset: 0.5, Color: red}, {Offset: 1, Color: red}}
	for _, tt := range []struct {
		name string
		g    Gradient
		want shape.Paint
		near string
	}{
		{"two colours", Gradient{Style: "linear", Start: Color{R: 255}, End: Color{B: 255}}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 1, Color: blue}}}, ""},
		{"linear", Gradient{Style: "linear", Angle: 135, Border: 0.5, Stops: three}, shape.Paint{Angle: 315, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 0.5, Color: red}, {Offset: 0.625, Color: green}, {Offset: 1, Color: blue}}}, ""},
		{"all border", Gradient{Style: "linear", Border: 1, Stops: three[:2]}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 1, Color: red}, {Offset: 1, Color: green}}}, ""},
		{"axial", Gradient{Style: "axial", Border: 0.5, Stops: three}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{
			{Offset: 0, Color: blue}, {Offset: 0.25, Color: blue}, {Offset: 0.4375, Color: green}, {Offset: 0.5, Color: red},
			{Offset: 0.5625, Color: green}, {Offset: 0.75, Color: blue}, {Offset: 1, Color: blue},
		}}, ""},
		{"radial", Gradient{Style: "radial", CX: 0.25, CY: 1, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Circle: true, Tile: [4]float64{-0.25, 0.5, 0.25, -0.5}, Stops: inward}, ""},
		{"ellipsoid", Gradient{Style: "ellipsoid", CX: 0.25, CY: 1, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Off: [2]float64{-0.5, 1}, Stops: inward}, ""},
		{"turned ellipsoid", Gradient{Style: "ellipsoid", CX: 0.5, CY: 0.5, Angle: 30, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Stops: inward}, "turned ellipsoid gradients are drawn upright"},
		{"square", Gradient{Style: "square", CX: 0.5, CY: 0.5, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Circle: true, Stops: inward}, "square gradients are drawn radial"},
		{"rectangular", Gradient{Style: "rectangular", CX: 0.5, CY: 0.5, Border: 0.5, Stops: three}, shape.Paint{Radial: true, Stops: inward}, "rectangular gradients are drawn ellipsoid"},
		{"unknown", Gradient{Style: "conical", Start: Color{R: 255}, End: Color{B: 255}}, shape.Paint{Angle: 90, Stops: []typeset.ColorStop{{Offset: 0, Color: red}, {Offset: 1, Color: blue}}}, "conical gradients are drawn linear"},
	} {
		got, near := tt.g.Paint(0.5)
		if got.Kind != shape.PaintGradient || got.Angle != tt.want.Angle || got.Radial != tt.want.Radial || got.Circle != tt.want.Circle || got.Off != tt.want.Off || got.Tile != tt.want.Tile || !slices.Equal(got.Stops, tt.want.Stops) || near != tt.near {
			t.Errorf("%s: %+v, %q, want %+v, %q", tt.name, got, near, tt.want, tt.near)
		}
	}
}
