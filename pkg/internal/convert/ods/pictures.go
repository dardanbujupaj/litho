package ods

import (
	"context"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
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
	pic = odf.CropPicture(odf.AdjustPicture(r.ctx, &r.adjusted, pic, p), p.Get("fo:clip"))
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
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: opacity, Content: pic.Paint(ctx, rect)}}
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
