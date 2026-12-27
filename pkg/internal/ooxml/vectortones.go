package ooxml

import (
	"context"
	imgcolor "image/color"
	"math"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TonedVector returns the vector picture pic with the flat colours of its
// paths and text, their alpha included, mapped by tone, as the pixels of
// a raster picture are: a flat colour is mapped as a pixel of that colour
// would be, and one mapped to alpha 0 paints nothing. Shadings, tiling
// patterns and embedded images are kept.
func TonedVector(pic *layout.Picture, tone func(imgcolor.NRGBA) imgcolor.NRGBA) *layout.Picture {
	col := func(c typeset.Color) typeset.Color {
		level := func(v float64) uint8 { return uint8(math.Round(max(0, min(1, v)) * 255)) } // at most 255: v is held to [0, 1]
		t := tone(imgcolor.NRGBA{R: level(c.R), G: level(c.G), B: level(c.B), A: level(c.A)})
		return typeset.Color{R: float64(t.R) / 255, G: float64(t.G) / 255, B: float64(t.B) / 255, A: float64(t.A) / 255}
	}
	draw := pic.Vector
	out := *pic
	out.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		return tonedFragments(draw(ctx, r), col, 0)
	}
	return &out
}

// tonedFragments returns copies of frags whose flat fill, stroke and text
// colours go through col, groups followed to [layout.MaxVectorDepth].
func tonedFragments(frags []typeset.Fragment, col func(typeset.Color) typeset.Color, depth int) []typeset.Fragment {
	out := make([]typeset.Fragment, 0, len(frags))
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Path:
			p := *v
			if v.Fill != nil && v.Fill.Shading == nil && v.Fill.Tiling == nil {
				fl := *v.Fill
				p.Fill = nil
				if fl.Color = col(fl.Color); fl.Color.A > 0 {
					p.Fill = &fl
				}
			}
			if v.Stroke != nil {
				st := *v.Stroke
				p.Stroke = nil
				if st.Color = col(st.Color); st.Color.A > 0 {
					p.Stroke = &st
				}
			}
			if p.Fill != nil || p.Stroke != nil {
				out = append(out, &p)
			}
		case *typeset.Text:
			t := *v
			if t.Color = col(t.Color); t.Color.A > 0 {
				out = append(out, &t)
			}
		case *typeset.Group:
			g := *v
			if depth < layout.MaxVectorDepth {
				g.Content = tonedFragments(v.Content, col, depth+1)
			}
			out = append(out, &g)
		default:
			out = append(out, f)
		}
	}
	return out
}
