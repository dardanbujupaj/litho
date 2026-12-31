package svg

import (
	"fmt"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// placedImage is the picture of an image element, nil when it cannot be
// drawn, and the box the element places it in, in its user space.
type placedImage struct {
	pic        *Raster
	x, y, w, h float64
}

// placeImage returns the picture the href of the image element n, styled st,
// names, through [Options.Image], and its box: a missing width or height is
// the picture's own (SVG 2, 5.4.6, auto), the other one keeping its ratio.
// It reports false for a box without area.
func (r *renderer) placeImage(n *html.Node, st *style) (placedImage, bool) {
	var pic *Raster
	if ref := strings.TrimSpace(href(n)); ref != "" {
		pic = r.raster(ref)
	}
	wl, wok := parseCSSLength(geometryOf(n, st, "width"))
	hl, hok := parseCSSLength(geometryOf(n, st, "height"))
	var w, h float64
	switch {
	case wok && hok:
		w, h = wl.resolve(r.lc(st), axisX), hl.resolve(r.lc(st), axisY)
	case pic == nil:
	case wok:
		w = wl.resolve(r.lc(st), axisX)
		h = w * pic.Height / pic.Width
	case hok:
		h = hl.resolve(r.lc(st), axisY)
		w = h * pic.Width / pic.Height
	default:
		w, h = pic.Width, pic.Height
	}
	pl := placedImage{pic: pic, x: r.length(n, "x", st, axisX, 0), y: r.length(n, "y", st, axisY, 0), w: w, h: h}
	return pl, numeric.Positive(w) && numeric.Positive(h)
}

// image draws an image element styled st (SVG 1.1, 5.7): its picture
// fitted into its box by preserveAspectRatio. A sliced picture is clipped to
// the box.
func (r *renderer) image(n *html.Node, st *style, s sink) {
	if !st.visible {
		return
	}
	pl, ok := r.placeImage(n, st)
	if !ok || pl.pic == nil {
		return
	}
	pic, x, y, w, h := pl.pic, pl.x, pl.y, pl.w, pl.h
	par := parseAspect(attrOf(n, "preserveAspectRatio"))
	rect := fitRect(pic.Width, pic.Height, par, x, y, w, h)
	box := bbox{x0: x, y0: y, x1: x + w, y1: y + h, ok: true}
	r.mark(s, box, nil)
	inner, done := r.open(s, n, st, &box)
	defer done()
	if inner.alpha < 1 {
		// An image carries no alpha of its own: a translucent one needs a
		// group, which the nesting cap has run out of.
		r.d.warn(warn.LimitReached, warn.Approximated, "a translucent image nested too deep is drawn opaque")
	}
	img := &typeset.Image{Rect: rect, Source: pic.Source}
	if par.slice && !par.none {
		c := &container{}
		r.emit(sink{c: c, pending: identity, alpha: 1, ctm: inner.ctm}, img)
		g := &typeset.Group{Clip: &typeset.Path{Ops: typeset.RectOps(typeset.Rect{X: x, Y: y, Width: w, Height: h}), Fill: &typeset.Fill{}}, Opacity: 1, Content: c.out}
		r.emit(inner, g)
		return
	}
	r.emit(inner, img)
}

// raster loads the picture ref names, once per reference.
func (r *renderer) raster(ref string) *Raster {
	d := r.d
	d.mu.Lock()
	pic, done := d.images[ref]
	d.mu.Unlock()
	if done {
		return pic
	}
	if d.opts.Image == nil {
		d.warn(warn.PictureUnreadable, warn.Omitted, "image elements are not drawn: no image loader")
	} else {
		p, err := d.opts.Image(r.ctx, ref)
		switch {
		case err != nil:
			d.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("an image element was left out: %v", err))
		case p == nil || p.Source == nil || !numeric.Positive(p.Width) || !numeric.Positive(p.Height):
			d.warn(warn.PictureUnreadable, warn.Omitted, "an image element was left out: the picture has no size")
		default:
			pic = p
		}
	}
	d.mu.Lock()
	d.images[ref] = pic
	d.mu.Unlock()
	return pic
}
