package docx

import (
	"context"
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// effectList returns the effects of a shape or a picture whose properties
// are spPr and whose style reference is style (ECMA-376 Part 1, 20.1.8.26
// effectLst, 20.1.4.2.7 effectRef), nil for none, and warns of the
// members litho does not draw.
func (d *document) effectList(spPr, style *ooxml.Element) *css.OfficeEffects {
	l := ooxml.ParseEffectList(spPr, style, d.theme)
	for _, n := range l.Undrawn {
		d.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a drawing's %s is not drawn", n))
	}
	if p := l.Effects.Preset; p != nil {
		if _, _, ok := officefx.PresetCopies(p); !ok {
			d.warn(warn.ContentUnsupported, warn.Omitted, "a drawing's preset shadow "+p.Name+" is not drawn")
			l.Effects.Preset = nil
		}
	}
	if l.Effects == (css.OfficeEffects{}) {
		return nil
	}
	return &l.Effects
}

// withEffects returns the picture pic with the effects fx drawn around
// it: the reflection, shadow and glow under it, its silhouette the paths
// it paints, or its box for a raster picture, then the vector copies of
// its preset shadow ([officefx.PresetUnder]); a blur, a fill overlay or a
// soft edge turn it into one bitmap ([officefx.Content]); an inner shadow
// paints over its fills and under its lines. fills returns the shape's fills
// in the box, which pic's content opens with, nil for a pic whose whole
// content the shadow falls in. withEffects returns pic itself when fx is nil.
func (d *document) withEffects(pic *layout.Picture, fx *css.OfficeEffects, fills func(typeset.Rect) []typeset.Fragment) *layout.Picture {
	if fx == nil || pic == nil {
		return pic
	}
	out := &layout.Picture{Width: pic.Width, Height: pic.Height, NoNaturalWidth: pic.NoNaturalWidth, NoNaturalHeight: pic.NoNaturalHeight, NoRatio: pic.NoRatio}
	out.Vector = func(ctx context.Context, r typeset.Rect) []typeset.Fragment {
		var content []typeset.Fragment
		if pic.Vector != nil {
			content = pic.Vector(ctx, r)
		} else if pic.Source != nil {
			content = []typeset.Fragment{&typeset.Image{Rect: r, Source: pic.Source}}
		}
		if len(content) == 0 {
			return nil
		}
		mem := limits.BudgetFrom(ctx)
		src := &officefx.Source{Paths: silhouette(mem, content, r, pic.Vector == nil), Bounds: r, Content: content}
		at := firstStroke(content)
		if src.Fills = src.Paths; fills != nil && fx.InnerShadow != nil {
			filled := fills(r)
			// A box drawn thinner than r may have lost some of them.
			at = min(len(filled), len(content))
			src.Fills = silhouette(mem, filled, r, false)
		}
		d.effectPixels.Bind(ctx)
		out, notes, err := officefx.Under(ctx, src, fx, &d.effectPixels)
		d.effectFailed(notes, err)
		if fx.Preset != nil {
			copies, _ := officefx.PresetUnder(src, fx.Preset)
			out = append(out, copies...)
		}
		inner, notes, err := officefx.Inner(ctx, src, fx, &d.effectPixels)
		d.effectFailed(notes, err)
		whole, notes, err := officefx.Content(ctx, src, fx, &d.effectPixels)
		d.effectFailed(notes, err)
		if whole != nil {
			content, at = []typeset.Fragment{whole}, 1
		}
		if inner != nil {
			content = slices.Insert(slices.Clip(content), at, inner)
		}
		return append(out, content...)
	}
	return out
}

// firstStroke returns the index in content of its first stroked path, the
// lines a shape paints after its fills, its length for none.
func firstStroke(content []typeset.Fragment) int {
	for i, c := range content {
		if p, ok := c.(*typeset.Path); ok && p.Stroke != nil {
			return i
		}
	}
	return len(content)
}

// effectFailed settles what drawing a drawing's effects noted and its
// error: an effect drawn coarser warns; an error that ends
// the conversion fails it, any other leaves the effect out with a
// warning.
func (d *document) effectFailed(notes officefx.Notes, err error) {
	if notes.Reduced {
		d.warn(warn.LimitReached, warn.Approximated, "drawing effects past "+effect.Caps()+" are drawn at a lower resolution")
	}
	switch {
	case err == nil:
	case limits.Stops(err):
		if d.err == nil {
			d.err = fmt.Errorf("drawing effects: %w", err)
		}
	default:
		d.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a drawing's effects are not drawn: %v", err))
	}
}

// silhouette returns the outlines the fragments frags paint, in page
// points: each filled path by its rule, each stroked one at its width, a
// group's under its transform; a picture's box r when box is set, the
// silhouette of a raster picture.
func silhouette(mem *limits.Budget, frags []typeset.Fragment, r typeset.Rect, box bool) []effect.Path {
	if box {
		return []effect.Path{{Ops: ooxml.RectPath(r).Ops}}
	}
	var out []effect.Path
	var walk func(frags []typeset.Fragment, m typeset.Matrix, depth int)
	walk = func(frags []typeset.Fragment, m typeset.Matrix, depth int) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Path:
				for _, p := range officefx.Outlines(mem, v) {
					p.Ops = mapOps(p.Ops, m)
					out = append(out, p)
				}
			case *typeset.Image:
				out = append(out, effect.Path{Ops: mapOps(ooxml.RectPath(v.Rect).Ops, m)})
			case *typeset.Group:
				if depth < layout.MaxVectorDepth {
					t := v.Transform
					if t == (typeset.Matrix{}) {
						t = typeset.Identity
					}
					walk(v.Content, compose(m, t), depth+1)
				}
			}
		}
	}
	walk(frags, typeset.Identity, 0)
	return out
}

// mapOps returns ops mapped by m, ops itself under the identity.
func mapOps(ops []typeset.PathOp, m typeset.Matrix) []typeset.PathOp {
	if m == typeset.Identity {
		return ops
	}
	out := make([]typeset.PathOp, len(ops))
	for i, op := range ops {
		out[i] = op
		for j := range op.P {
			p := op.P[j]
			out[i].P[j] = typeset.Point{X: float64(m.A*p.X) + float64(m.C*p.Y) + m.E, Y: float64(m.B*p.X) + float64(m.D*p.Y) + m.F}
		}
	}
	return out
}

// compose returns the map that applies b, then a.
func compose(a, b typeset.Matrix) typeset.Matrix {
	return typeset.Matrix{
		A: float64(a.A*b.A) + float64(a.C*b.B),
		B: float64(a.B*b.A) + float64(a.D*b.B),
		C: float64(a.A*b.C) + float64(a.C*b.D),
		D: float64(a.B*b.C) + float64(a.D*b.D),
		E: float64(a.A*b.E) + float64(a.C*b.F) + a.E,
		F: float64(a.B*b.E) + float64(a.D*b.F) + a.F,
	}
}
