package slides

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestTurnedShadow_TurnsOffsetsWithTheShape locks ECMA-376 Part 1,
// 20.1.8.45 outerShdw rotWithShape: a shadow that turns with its shape
// has its offsets turned clockwise by the shape's rotation, one that does
// not keeps the slide's.
//
// # Corpus evidence
//
//   - litho/pptx: effects-shadow prints in PowerPoint the shadow of its
//     right arrow turned 90 degrees, 15 pt toward 0 degrees with
//     rotWithShape 1, 15 pt below the arrow.
func TestTurnedShadow_TurnsOffsetsWithTheShape(t *testing.T) {
	t.Parallel()
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	s := &Shape{Rotation: 90, Shadow: &Shadow{OffsetX: 15, RotateWithShape: true}}
	got := turnedShadow(s)
	if !near(got.Shadow.OffsetX, 0) || !near(got.Shadow.OffsetY, 15) {
		t.Errorf("offsets %v, %v, want 0, 15", got.Shadow.OffsetX, got.Shadow.OffsetY)
	}
	if s.Shadow.OffsetX != 15 || s.Shadow.OffsetY != 0 {
		t.Errorf("the shape's own shadow changed: %+v", s.Shadow)
	}
	fixed := &Shape{Rotation: 30, Shadow: &Shadow{OffsetX: 15}}
	if turnedShadow(fixed) != fixed {
		t.Error("a shadow that does not turn with its shape moved")
	}
}

// TestTranslucentShadow_FadesWithTheOnePaint checks that the shadow of a
// shape of one translucent paint, a fill or a line, has its alpha, and that
// one of a shape of both keeps its own.
func TestTranslucentShadow_FadesWithTheOnePaint(t *testing.T) {
	t.Parallel()
	half := css.Color{A: 0.5}
	fill, line := Fill{Kind: FillSolid, Color: half}, Line{Color: half, Width: 4}
	for _, tc := range []struct {
		name string
		s    Shape
		want float64
	}{
		{"fill", Shape{Fill: fill}, 0.3},
		{"line", Shape{Line: line}, 0.3},
		{"both", Shape{Fill: fill, Line: line}, 0.6},
	} {
		tc.s.Shadow = &Shadow{Opacity: 0.6}
		if got := translucentShadow(&tc.s).Shadow.Opacity; got != tc.want {
			t.Errorf("%s: opacity %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestCameraShadow checks that a shape its 3-D scene turns a quarter turn
// casts, under PowerPoint's rules, the shadow of its flat form turned with
// it: one a quarter as tall as the shape is a quarter as wide on the slide.
func TestCameraShadow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		effects       EffectRules
		width, height float64
	}{
		{"PowerPoint", EffectsPowerPoint, 5, 200},
		{"Impress", EffectsImpress, 20, 50},
	} {
		s := &Shape{
			Box:    typeset.Rect{X: 100, Y: 100, Width: 200, Height: 20},
			Scene:  &shape.Scene{Camera: "orthographicFront", HasRot: true, Rev: 90},
			Shadow: &Shadow{ScaleY: 0.25, Opacity: 1},
		}
		b := &builder{doc: &Document{Effects: tc.effects}}
		turned := transformRect(shapeMatrix(s, s.Box), s.Box)
		got := transformRect(shadowMatrix(b.cameraShadow(s, s.Box, typeset.Identity).Shadow, turned), turned)
		if !near(got.Width, tc.width, 0.01) || !near(got.Height, tc.height, 0.01) {
			t.Errorf("%s: shadow %.2f by %.2f, want %v by %v", tc.name, got.Width, got.Height, tc.width, tc.height)
		}
	}
}
