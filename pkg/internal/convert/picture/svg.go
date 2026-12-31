package picture

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// cssPixel is a CSS pixel in points (CSS Values 4, 6.2: 96 to the inch).
const cssPixel = 0.75

// The default size of a drawing that states neither a size nor a view
// box: CSS Images 3, 4.3 gives a replaced element without a natural size
// 300 by 150 CSS pixels.
const (
	defaultSVGWidth  = 300 * cssPixel
	defaultSVGHeight = 150 * cssPixel
)

// maxSVGDepth bounds the group nesting of a drawing placed on a page, as
// the layout bounds a vector picture's: the typeset model nests groups 24
// deep (limits.MaxGroupDepth), and the page's own group takes one.
// Anti-DoS guard of litho's stack, not spec-mandated.
const maxSVGDepth = 20

// svg draws the SVG file data on a page of its own, as vector content
// tagged as a Figure: drawn by package svg as an HTML page draws an SVG
// picture, its text shaped in fonts and falling back as Chromium does, its
// image elements left out with a warning. The page is its width and
// height, else its view box, in CSS pixels; the root's title is the
// document's title and the figure's description, its desc the figure's
// description when it has no title (SVG 2, 5.9: title is the element's
// accessible name, desc its description).
func (c *converter) svg(ctx context.Context, data []byte, fonts *text.Fonts) error {
	doc, err := svg.Parse(ctx, data, svg.Options{Fonts: fonts, Fallback: text.FallbackChromium, Logger: c.opts.Logger})
	switch {
	case errors.Is(err, svg.ErrNotSVG), errors.Is(err, svg.ErrEntityNesting):
		return fmt.Errorf("%w: SVG: %w", office.ErrMalformed, err)
	case err != nil:
		return err
	}
	w, h := svgSize(doc)
	c.pages++
	pw, ph, r := c.pageFor(w, h)
	c.doc.Metadata.Title = doc.Title()
	fig := &typeset.StructElem{Role: "Figure", Alt: cmp.Or(c.doc.Metadata.Title, doc.Description())}
	var content []typeset.Fragment
	if frags := doc.Draw(ctx, r); len(frags) > 0 {
		frags, lossy := typeset.FitDepth(frags, maxSVGDepth)
		if lossy {
			c.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("groups of the drawing nested deeper than %d are drawn without the clip or the blending of those around them", maxSVGDepth))
		}
		content = []typeset.Fragment{&typeset.Group{Opacity: 1, Transform: typeset.Identity, Content: adopt(frags, fig)}}
	}
	// The drawing is charged as it is made, for as long as the page holds it.
	if err := limits.BudgetFrom(ctx).Err(); err != nil {
		return err
	}
	for _, w := range doc.Warnings() {
		w.Page = c.pages
		c.doc.Warnings = append(c.doc.Warnings, w)
	}
	return c.addPage(ctx, &typeset.Page{Width: pw, Height: ph, Content: content, Fitted: c.fitted()}, fig)
}

// svgSize returns a drawing's page size in points: its width and height,
// one of them through its ratio when the other is missing (CSS Images 3,
// 4.3), else its view box, in CSS pixels, else 300 by 150 CSS pixels.
func svgSize(doc *svg.Document) (float64, float64) {
	w, h := defaultSVGWidth, defaultSVGHeight
	s := doc.Size()
	ratio := s.Ratio
	if vw, vh, ok := doc.ViewBox(); ok {
		w, h = vw*cssPixel, vh*cssPixel
		ratio = vw / vh
	}
	switch {
	case s.HasWidth && s.HasHeight:
		w, h = s.Width, s.Height
	case s.HasWidth:
		w = s.Width
		if ratio > 0 {
			h = w / ratio
		}
	case s.HasHeight:
		h = s.Height
		if ratio > 0 {
			w = h * ratio
		}
	}
	if !(w > 0) || !(h > 0) {
		w, h = defaultSVGWidth, defaultSVGHeight
	}
	return w, h
}

// adopt hangs the leaves of frags, a drawing this page alone holds, from
// parent, and returns frags. It changes them where they are: a copy of each
// would weigh as much again as a small shape does.
func adopt(frags []typeset.Fragment, parent *typeset.StructElem) []typeset.Fragment {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Group:
			adopt(v.Content, parent)
		case *typeset.Text:
			v.Parent = parent
		case *typeset.Image:
			v.Parent = parent
		case *typeset.Path:
			v.Parent = parent
		}
	}
	return frags
}
