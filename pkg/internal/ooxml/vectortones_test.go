package ooxml

import (
	"context"
	"testing"

	imgcolor "image/color"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestTonedVectorReachesEveryGroup tones a picture whose path stands in more
// groups than a page nests: the path is painted in its place all the same
// ([typeset.FitDepth]), so it takes the tone as well.
func TestTonedVectorReachesEveryGroup(t *testing.T) {
	t.Parallel()
	var f typeset.Fragment = &typeset.Path{Fill: &typeset.Fill{Color: typeset.Color{G: 1, A: 1}}}
	for range 3 * layout.MaxVectorDepth {
		f = &typeset.Group{Opacity: 1, Transform: typeset.Identity, Content: []typeset.Fragment{f}}
	}
	pic := &layout.Picture{Width: 1, Height: 1, Vector: func(context.Context, typeset.Rect) []typeset.Fragment { return []typeset.Fragment{f} }}
	red := func(imgcolor.NRGBA) imgcolor.NRGBA { return imgcolor.NRGBA{R: 255, A: 255} }
	got := TonedVector(pic, red).Vector(t.Context(), typeset.Rect{Width: 1, Height: 1})[0]
	for {
		g, ok := got.(*typeset.Group)
		if !ok {
			break
		}
		got = g.Content[0]
	}
	if c := got.(*typeset.Path).Fill.Color; c != (typeset.Color{R: 1, A: 1}) {
		t.Errorf("the innermost path is painted in %v, want the tone's red", c)
	}
}
