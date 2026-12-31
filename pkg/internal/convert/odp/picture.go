package odp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// picResult is one decoded picture, nil when it is not drawn.
type picResult struct {
	pic *layout.Picture
	// pdfErr, set when pic is nil, is why an embedded PDF file does not
	// draw: its frame then draws its replacement picture.
	pdfErr error
}

// picture decodes the picture an element holds through xlink:href or
// office:binary-data (ODF 1.3, Part 3, 10.4.4 draw:image, 16.42.6
// draw:fill-image, 16.34 text:list-level-style-image), nil with a
// warning for one it does not draw. A package entry is decoded once.
func (r *reader) picture(el *odf.Element) *layout.Picture {
	key := el.A(odf.NSXLink, "href")
	if key == "" {
		key = fmt.Sprintf("binary:%p", el)
	}
	if res, ok := r.pics[key]; ok {
		return res.pic
	}
	res := &picResult{pic: r.decodePicture(el)}
	res.pdfErr, r.pdfErr = r.pdfErr, nil
	r.pics[key] = res
	return res.pic
}

// pdfFailure returns why the picture of el, an embedded PDF file, does not
// draw, nil for any other picture or one that draws.
func (r *reader) pdfFailure(el *odf.Element) error {
	key := el.A(odf.NSXLink, "href")
	if key == "" {
		key = fmt.Sprintf("binary:%p", el)
	}
	if res, ok := r.pics[key]; ok {
		return res.pdfErr
	}
	return nil
}

// decodePicture reads and decodes one picture: PNG, JPEG, GIF, BMP, TIFF,
// SVG, EMF or WMF; the StarView metafile is not drawn.
func (r *reader) decodePicture(el *odf.Element) *layout.Picture {
	data, err := r.pkg.PictureBytes(r.ctx, el)
	switch {
	case errors.Is(err, odf.ErrExternalPicture):
		r.warn("external-picture", warn.PictureMissing, warn.Omitted, "a linked picture outside the package is not fetched")
		return nil
	case r.stop(err):
		return nil
	case err != nil:
		r.warn("missing-picture", warn.PictureMissing, warn.Omitted, fmt.Sprintf("a picture is not read: %v", err))
		return nil
	}
	d := odf.PictureDecoder{Fonts: r.fonts, SVG: naturalSVG, Warn: r.warn, Stop: r.stop}
	// The frame warns of a PDF that does not draw, drawing its replacement
	// picture if it has one (see [reader.frame]).
	pic, err := d.Decode(r.ctx, data, el.A(odf.NSXLink, "href"))
	r.pdfErr = err
	return pic
}

// naturalSVG returns the SVG drawing doc at the size it gives, else as
// wide as a drawing without one and of the proportions of its viewBox.
func naturalSVG(doc *svg.Document) *layout.Picture {
	s := doc.Size()
	w, h := s.Width, s.Height
	if !s.HasWidth || !s.HasHeight || w <= 0 || h <= 0 {
		w, h = odf.SVGWidth, odf.SVGHeight
		if !numeric.Positive(s.Ratio) {
			// A drawing of neither size nor viewBox Impress fits by
			// its content's bounds, which the drawing does not give:
			// it fills the frame as the SVG viewport rules place it.
			return &layout.Picture{Width: w, Height: h, Vector: doc.Draw}
		}
		h = w / s.Ratio
	}
	return stretchedSVG(doc, w, h)
}

// stretchedSVG returns the SVG drawing doc of natural size w by h as a
// picture that, placed in an area, fills it whatever its proportions, as
// Impress stretches an SVG graphic to its frame like any other picture:
// the drawing laid out at its natural size, then scaled to the area.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf105362's master frame of 28.3 by 21.1 cm holding a
//     square SVG of a viewBox alone prints black over the whole slide.
func stretchedSVG(doc *svg.Document, w, h float64) *layout.Picture {
	return &layout.Picture{Width: w, Height: h, NoRatio: true, Vector: func(ctx context.Context, area typeset.Rect) []typeset.Fragment {
		if w <= 0 || h <= 0 {
			return nil
		}
		m := typeset.Matrix{A: area.Width / w, D: area.Height / h, E: area.X, F: area.Y}
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: doc.Draw(ctx, typeset.Rect{Width: w, Height: h})}}
	}}
}

// object returns the chart a draw:object embeds (ODF 1.3, Part 3,
// 10.4.6.2): the object directory its xlink:href names whose manifest
// media type is a chart's, or the inline office:document of a flat
// document that says it is one; nil for any other object, whose
// replacement picture is drawn instead.
func (r *reader) object(obj *odf.Element) *chart.Chart {
	var (
		c   *chart.Chart
		err error
	)
	if inline := obj.Child(odf.NSOffice, "document"); inline != nil {
		if inline.A(odf.NSOffice, "mimetype") != odf.MimeChart {
			r.warn("object", warn.ContentUnsupported, warn.Approximated, "embedded objects other than charts are drawn as their replacement picture")
			return nil
		}
		c, err = odf.ChartFromDocument(r.ctx, inline, inline)
	} else {
		dir := strings.TrimSuffix(strings.TrimPrefix(obj.A(odf.NSXLink, "href"), "./"), "/")
		if dir == "" || strings.Contains(dir, "://") || r.pkg.Flat {
			return nil
		}
		if r.pkg.MediaType(dir+"/") != odf.MimeChart && r.pkg.MediaType(dir) != odf.MimeChart {
			r.warn("object", warn.ContentUnsupported, warn.Approximated, "embedded objects other than charts are drawn as their replacement picture")
			return nil
		}
		c, err = odf.ParseChart(r.ctx, r.pkg, dir)
	}
	if err != nil {
		if r.stop(err) {
			return nil
		}
		r.warn("chart-malformed", warn.PartMalformed, warn.Approximated, "a chart does not parse and is drawn as its replacement picture: "+err.Error())
		return nil
	}
	for _, w := range c.Warnings {
		r.warn(chartWarning(w.Code), w.Code, w.Effect, w.Message)
	}
	return c
}

// translucent returns pic painted at opacity op, in [0, 1) (ODF 1.3, Part
// 3, 20.140 draw:image-opacity), as a picture that draws pic in a group
// of that opacity.
func translucent(pic *layout.Picture, op float64) *layout.Picture {
	if op <= 0 {
		return &layout.Picture{Width: pic.Width, Height: pic.Height, Vector: func(context.Context, typeset.Rect) []typeset.Fragment { return nil }}
	}
	src := pic
	return &layout.Picture{Width: pic.Width, Height: pic.Height, Vector: func(ctx context.Context, rect typeset.Rect) []typeset.Fragment {
		content := src.Paint(ctx, rect)
		return []typeset.Fragment{&typeset.Group{Opacity: op, Content: content}}
	}}
}
