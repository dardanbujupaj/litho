package ods

import (
	"context"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// styledPicture returns the picture pic of the frame el as its graphic style
// draws it: in its colors ([odf.AdjustPicture]), cut to its fo:clip,
// mirrored (ODF 1.3, Part 3, 20.402 style:mirror) and at its opacity (20.140
// draw:image-opacity), as odt and odp draw theirs.
func (r *reader) styledPicture(el *odf.Element, pic *layout.Picture) *layout.Picture {
	if pic == nil {
		return nil
	}
	p := r.styles.Resolve(odf.ScopeContent, odf.FamilyGraphic, el.A(odf.NSDraw, "style-name"), odf.GraphicProps)
	pic = cropped(odf.AdjustPicture(r.ctx, &r.adjusted, pic, p), p.Get("fo:clip"))
	if msg := r.adjusted.Cut(); msg != "" {
		r.warn("picture-adjust", warn.LimitReached, warn.Approximated, msg)
	}
	if msg := r.adjusted.Unread(); msg != "" {
		r.warn("picture-adjust-unread", warn.PictureUnreadable, warn.Approximated, msg)
	}
	mirror := p.Get("style:mirror")
	flipH, flipV := strings.Contains(mirror, "horizontal"), strings.Contains(mirror, "vertical")
	opacity := 1.0
	if v, ok := odf.Percent(p.Get("draw:image-opacity")); ok {
		opacity = max(0, min(v, 1))
	}
	if !flipH && !flipV && opacity == 1 {
		return pic
	}
	out := *pic
	out.Source = nil
	out.Vector = func(ctx context.Context, rect typeset.Rect) []typeset.Fragment {
		if opacity == 0 {
			return nil
		}
		m := typeset.Identity
		if flipH {
			m.A, m.E = -1, float64(2*rect.X)+rect.Width
		}
		if flipV {
			m.D, m.F = -1, float64(2*rect.Y)+rect.Height
		}
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: opacity, Content: pictureContent(ctx, pic, rect)}}
	}
	return &out
}

// pictureContent returns what pic paints in rect.
func pictureContent(ctx context.Context, pic *layout.Picture, rect typeset.Rect) []typeset.Fragment {
	switch {
	case pic.Vector != nil:
		return pic.Vector(ctx, rect)
	case pic.Source != nil:
		return []typeset.Fragment{&typeset.Image{Rect: rect, Source: pic.Source}}
	}
	return nil
}

// cropped returns pic cut to fo:clip, "rect(top, right, bottom, left)"
// (ODF 1.3, Part 3, 20.186; XSL 1.0, 7.21.1): the insets in the
// picture's natural size; the picture keeps its frame's box and shows
// the rest. pic itself for no clip, one that does not parse or one that
// leaves nothing.
func cropped(pic *layout.Picture, clip string) *layout.Picture {
	inner, ok := strings.CutPrefix(strings.TrimSpace(clip), "rect(")
	if !ok {
		return pic
	}
	parts := strings.FieldsFunc(strings.TrimSuffix(inner, ")"), func(r rune) bool { return r == ',' || r == ' ' })
	if len(parts) != 4 {
		return pic
	}
	var in [4]float64
	for i, p := range parts {
		v, ok := odf.Length(p)
		if !ok && p != "auto" {
			return pic
		}
		in[i] = max(v, 0)
	}
	w := pic.Width - in[css.Left] - in[css.Right]
	h := pic.Height - in[css.Top] - in[css.Bottom]
	if w <= 0 || h <= 0 || in == [4]float64{} {
		return pic
	}
	out := *pic
	out.Width, out.Height, out.Source = w, h, nil
	out.Vector = func(ctx context.Context, rect typeset.Rect) []typeset.Fragment {
		sx, sy := rect.Width/w, rect.Height/h
		full := typeset.Rect{X: rect.X - float64(in[css.Left]*sx), Y: rect.Y - float64(in[css.Top]*sy), Width: pic.Width * sx, Height: pic.Height * sy}
		return []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: shape.RectOps(rect)}, Content: pictureContent(ctx, pic, full)}}
	}
	return &out
}

// replaced warns of what the frame el holds that its replacement picture
// stands for: an embedded object, unless read says it is one the conversion
// reads, audio or video.
func (r *reader) replaced(el *odf.Element, read bool) {
	for _, k := range el.Children {
		switch {
		case k.Is(odf.NSDraw, "object") && !read:
			r.warn("object", warn.ContentUnsupported, warn.Approximated, "embedded objects other than charts are drawn as their replacement picture")
		case k.Is(odf.NSDraw, "object-ole") && !read:
			r.warn("ole-object", warn.ContentUnsupported, warn.Approximated, "embedded OLE objects are drawn as their replacement picture")
		case k.Is(odf.NSDraw, "plugin"):
			r.warn("media", warn.ContentUnsupported, warn.Approximated, "audio and video are drawn as their replacement picture")
		case k.Is(odf.NSDraw, "image") && len(paragraphsOf(r.ctx, k)) > 0:
			r.warn("picture-text", warn.ContentUnsupported, warn.Omitted, "the text over a picture is not drawn")
		}
	}
}

// undrawnFrame warns of what the frame el holds and no replacement picture
// stands for, but an object the conversion reads.
func (r *reader) undrawnFrame(el *odf.Element, read bool) {
	for _, k := range el.Children {
		switch {
		case k.Is(odf.NSDraw, "object") && !read:
			r.warn("object", warn.ContentUnsupported, warn.Omitted, "an embedded object without a picture of it is left out")
		case k.Is(odf.NSDraw, "object-ole") && !read:
			r.warn("ole-objects", warn.ContentUnsupported, warn.Omitted, "embedded OLE objects are not drawn")
		case k.Is(odf.NSDraw, "plugin"):
			r.warn("media", warn.ContentUnsupported, warn.Omitted, "audio and video without a replacement picture are not drawn")
		case k.Is(odf.NSDraw, "applet"), k.Is(odf.NSDraw, "floating-frame"), k.Is(odf.NSTable, "table"):
			r.warn("frame-"+k.Name.Local, warn.ContentUnsupported, warn.Omitted, "a "+warn.Shown(k.Name.Local)+" in a frame is not drawn")
		}
	}
}

// shadowLeftOut warns of the shadow the graphic style of the frame or shape
// el gives it (ODF 1.3, Part 3, 20.158 to 20.161).
func (r *reader) shadowLeftOut(el *odf.Element) {
	if r.styles.Resolve(odf.ScopeContent, odf.FamilyGraphic, el.A(odf.NSDraw, "style-name"), odf.GraphicProps).Get("draw:shadow") == "visible" {
		r.warn("shadow", warn.ContentUnsupported, warn.Approximated, "the shadows of drawings are not drawn")
	}
}
