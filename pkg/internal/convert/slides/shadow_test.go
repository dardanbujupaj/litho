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
			Box:   typeset.Rect{X: 100, Y: 100, Width: 200, Height: 20},
			Scene: &shape.Scene{Camera: "orthographicFront", HasRot: true, Rev: 90},
			// A preset shadow of two copies casts both.
			Shadow: &Shadow{ScaleY: 0.25, Opacity: 1}, ShadowUnder: &Shadow{ScaleY: 0.25, Opacity: 1},
		}
		b := &builder{doc: &Document{Effects: tc.effects}}
		turned := shapeMatrix(s, s.Box).Bounds(s.Box)
		cast := b.cameraShadow(s, s.Box, typeset.Identity)
		for i, sh := range []*Shadow{cast.Shadow, cast.ShadowUnder} {
			got := shadowMatrix(sh, turned).Bounds(turned)
			if !near(got.Width, tc.width, 0.01) || !near(got.Height, tc.height, 0.01) {
				t.Errorf("%s: shadow %d is %.2f by %.2f, want %v by %v", tc.name, i, got.Width, got.Height, tc.width, tc.height)
			}
		}
	}
}

// TestSilhouette_ClippedContent checks what a clipped group adds to a
// silhouette: its clip under a fill that reaches it, the lines alone that
// stand inside a clip open past the slide, and nothing for text alone.
func TestSilhouette_ClippedContent(t *testing.T) {
	t.Parallel()
	open := typeset.Rect{X: 10, Y: -1000, Width: 100, Height: 2000}
	line := typeset.Rect{X: 20, Y: 30, Width: 40, Height: 1}
	fill := func(r typeset.Rect) typeset.Fragment {
		return &typeset.Path{Ops: typeset.RectOps(r), Fill: &typeset.Fill{}}
	}
	for _, tc := range []struct {
		name    string
		clip    typeset.Rect
		content typeset.Fragment
		want    *typeset.Rect
		flat    bool
	}{
		{"covered", line, fill(open), &line, false},
		{"as large", line, fill(line), &line, false},
		{"inside", open, fill(line), &line, true},
		{"text", open, &typeset.Text{}, nil, false},
	} {
		got := silhouetteOf([]typeset.Fragment{&typeset.Group{Opacity: 1, Clip: &typeset.Path{Ops: typeset.RectOps(tc.clip), Fill: &typeset.Fill{}}, Content: []typeset.Fragment{tc.content}}}, typeset.Identity)
		switch {
		case tc.want == nil:
			if got != nil {
				t.Errorf("%s: silhouette %+v, want none", tc.name, got.bounds)
			}
		case got == nil:
			t.Errorf("%s: no silhouette", tc.name)
		case got.bounds != *tc.want || got.flat != tc.flat || !got.filled:
			t.Errorf("%s: silhouette %+v flat %v filled %v, want %+v flat %v", tc.name, got.bounds, got.flat, got.filled, *tc.want, tc.flat)
		}
	}
}

// TestSilhouette_ShapedClip checks that a picture a little smaller than the
// pentagon it is clipped to covers the pentagon, not its own rectangle.
func TestSilhouette_ShapedClip(t *testing.T) {
	t.Parallel()
	pt := func(x, y float64) [3]typeset.Point { return [3]typeset.Point{{X: x, Y: y}} }
	clip := []typeset.PathOp{
		{Kind: typeset.MoveTo, P: pt(0, 0)},
		{Kind: typeset.LineTo, P: pt(80, 0)},
		{Kind: typeset.LineTo, P: pt(100, 50)},
		{Kind: typeset.LineTo, P: pt(80, 100)},
		{Kind: typeset.LineTo, P: pt(0, 100)},
		{Kind: typeset.ClosePath},
	}
	got := silhouetteOf([]typeset.Fragment{&typeset.Group{
		Opacity: 1, Clip: &typeset.Path{Ops: clip, Fill: &typeset.Fill{}},
		Content: []typeset.Fragment{&typeset.Image{Rect: typeset.Rect{Width: 99, Height: 100}}},
	}}, typeset.Identity)
	if got == nil || len(got.paths) != 1 || len(got.paths[0].Ops) != len(clip) {
		t.Fatalf("silhouette %+v, want the pentagon", got)
	}
}

// TestSilhouetteLined_Clips checks that a clipped group covers its clip in an
// Impress silhouette whatever it paints there, and what it paints in a
// PowerPoint one.
func TestSilhouetteLined_Clips(t *testing.T) {
	t.Parallel()
	clip := typeset.Rect{X: 10, Y: 10, Width: 100, Height: 50}
	line := typeset.Rect{X: 20, Y: 30, Width: 40, Height: 1}
	for _, tc := range []struct {
		clips   bool
		content typeset.Fragment
		want    *typeset.Rect
	}{
		{true, &typeset.Path{Ops: typeset.RectOps(line), Fill: &typeset.Fill{}}, &clip},
		{true, &typeset.Text{}, &clip},
		{false, &typeset.Path{Ops: typeset.RectOps(line), Fill: &typeset.Fill{}}, &line},
		{false, &typeset.Text{}, nil},
	} {
		got := silhouetteLined([]typeset.Fragment{&typeset.Group{
			Opacity: 1, Clip: &typeset.Path{Ops: typeset.RectOps(clip), Fill: &typeset.Fill{}}, Content: []typeset.Fragment{tc.content},
		}}, typeset.Identity, 1, tc.clips)
		if (got == nil) != (tc.want == nil) || got != nil && got.bounds != *tc.want {
			t.Errorf("clips %v, %T: silhouette %+v, want %+v", tc.clips, tc.content, got, tc.want)
		}
	}
}
