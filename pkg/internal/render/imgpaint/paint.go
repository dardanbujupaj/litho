package imgpaint

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"math"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// rowsPerContextCheck is how many device rows run between two checks of the
// context. A row costs at most the canvas width times (maxBoxTaps+1)² taps on
// each of three sample grids, the image's and two masks', so 32 rows keeps
// cancellation prompt without a check per pixel.
const rowsPerContextCheck = 32

// Params says where and how an image is painted.
type Params struct {
	// Matrix maps the image's unit square to device space: the current
	// transformation matrix composed with the page's device matrix
	// (ISO 32000-1, 8.9.4).
	Matrix geom.Matrix
	// Origin is the device pixel the canvas's pixel (0, 0) is. Which
	// sample a pixel's centre reads is computed at its device pixel, so a
	// canvas holding part of the device, a group's or a window's, paints
	// each pixel as the whole device does.
	Origin image.Point
	// Interpolate is the image's /Interpolate (ISO 32000-1, 8.9.5.3, Table
	// 89). For [DrawStencil] it is the mask's own.
	Interpolate bool
	// Opacity is the constant alpha (ISO 32000-1, 11.6.4.4, /ca). The zero
	// value paints opaque.
	Opacity surface.Opacity
	// Clip is the current clip as coverage, the size of the canvas; nil
	// clips nothing.
	Clip *surface.Mask
	// ClipRect, when not empty, is the part of the canvas Clip covers,
	// Clip then having its size: the canvas pixels outside it are clipped
	// away. A clip over the pixels an image can reach costs those pixels
	// rather than the canvas's.
	ClipRect image.Rectangle
}

// clipRow returns the clip's coverage of the canvas pixels [x0, x1) of row y,
// all of them inside ClipRect where it is set.
func (p *Params) clipRow(y, x0, x1 int) []float32 {
	at := y*p.Clip.Width + x0 // fits int: a pixel of the clip, whose size checkClip matched to the canvas
	if !p.ClipRect.Empty() {
		at = (y-p.ClipRect.Min.Y)*p.Clip.Width + x0 - p.ClipRect.Min.X // fits int: a pixel of the clip
	}
	return p.Clip.A[at : at+x1-x0]
}

// checkClip reports a clip that does not fit the canvas dst.
func (p *Params) checkClip(dst *surface.Canvas) error {
	switch {
	case p.Clip == nil:
		return nil
	case p.ClipRect.Empty():
		if p.Clip.Width != dst.Width || p.Clip.Height != dst.Height {
			return fmt.Errorf("%w: %dx%d clip on a %dx%d canvas", ErrBadClip, p.Clip.Width, p.Clip.Height, dst.Width, dst.Height)
		}
	case p.Clip.Width != p.ClipRect.Dx() || p.Clip.Height != p.ClipRect.Dy() || !p.ClipRect.In(image.Rect(0, 0, dst.Width, dst.Height)):
		return fmt.Errorf("%w: %dx%d clip over %v on a %dx%d canvas", ErrBadClip, p.Clip.Width, p.Clip.Height, p.ClipRect, dst.Width, dst.Height)
	}
	return nil
}

// Masks are the transparency an image's dictionary adds to its colour.
type Masks struct {
	// SMask is the /SMask plane ([SoftMask]), the image's own opacity in its
	// place ([OwnAlpha]), or nil.
	SMask *Alpha
	// Matte is the soft mask's /Matte converted to sRGB on 0 to 1, or nil.
	// Set it only when the colour still holds the preblended samples
	// (ISO 32000-1, 11.6.5.3): the decoder's DecodeImage already undoes the
	// preblending, DecodeImageSamples does not. It needs SMask.
	Matte []float32
	// Mask is the /Mask plane, a stencil ([StencilMask]) or a colour key
	// ([ColorKey]), or nil.
	Mask *Alpha
}

// source reads the colour of a decoded image, sample by sample.
type source struct {
	pix        []uint8
	stride, ch int
}

// newSource wraps img for sampling. A Gray, RGBA or NRGBA image, which is
// what the decoder returns, is read in place; any other is copied once into
// RGBA. Only colour is read: transparency comes from [Masks].
func newSource(img image.Image) source {
	switch m := img.(type) {
	case *image.Gray:
		return source{pix: m.Pix, stride: m.Stride, ch: 1}
	case *image.RGBA:
		return source{pix: m.Pix, stride: m.Stride, ch: 4}
	case *image.NRGBA:
		return source{pix: m.Pix, stride: m.Stride, ch: 4}
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return source{pix: rgba.Pix, stride: rgba.Stride, ch: 4}
}

// rgb returns the colour of sample (i, j) on 0 to 1.
func (s *source) rgb(i, j int) (float32, float32, float32) {
	o := j*s.stride + i*s.ch
	if s.ch == 1 {
		v := float32(s.pix[o]) * (1.0 / 255)
		return v, v, v
	}
	return float32(s.pix[o]) * (1.0 / 255), float32(s.pix[o+1]) * (1.0 / 255), float32(s.pix[o+2]) * (1.0 / 255)
}

// Draw paints img onto dst under p, made transparent by masks. img is the
// decoder's reading of an image XObject (ISO 32000-1, 8.9.5). An img with
// empty bounds, or a matrix that maps the unit square to a line or a point,
// paints nothing.
//
// Draw returns an error wrapping [ErrBadMask] for a plane with a side that is
// not positive or too few values, or for a Matte without three components or
// without an SMask, and one wrapping [ErrBadClip] for a clip that does not fit
// dst. When ctx ends it returns an error wrapping ctx's, and dst may be partly
// painted.
func Draw(ctx context.Context, dst *surface.Canvas, img image.Image, masks Masks, p Params) error {
	b := img.Bounds()
	if b.Empty() {
		return nil
	}
	if masks.Matte != nil && (len(masks.Matte) != 3 || masks.SMask == nil) {
		return fmt.Errorf("%w: a /Matte of %d components needs an sRGB triple and a soft mask", ErrBadMask, len(masks.Matte))
	}
	src := newSource(img)
	job := job{src: &src, w: b.Dx(), h: b.Dy(), interpolate: p.Interpolate}
	if masks.Matte != nil {
		job.matte = [3]float32{masks.Matte[0], masks.Matte[1], masks.Matte[2]}
		job.matted = true
	}
	for _, plane := range []*Alpha{masks.Mask, masks.SMask} {
		if plane == nil {
			continue
		}
		if err := plane.valid(); err != nil {
			return err
		}
		// A matted soft mask is never folded: the preblended colour is
		// already premultiplied toward the matte, and the preblending is
		// undone with the mask's own value after filtering, below.
		if job.matted && plane == masks.SMask {
			continue
		}
		// A plane on the image's own grid is folded into the colour taps, so
		// the colour is filtered premultiplied.
		if plane.Width == job.w && plane.Height == job.h {
			job.folded = append(job.folded, plane)
			continue
		}
		job.separate = append(job.separate, plane)
	}
	if job.matted {
		job.matteIndex = len(job.separate)
		job.separate = append(job.separate, masks.SMask)
	}
	return job.run(ctx, dst, p)
}

// DrawStencil paints an image mask in the fill colour r, g, b (sRGB on 0 to 1)
// under p (ISO 32000-1, 8.9.6.2). mask is its plane ([StencilMask]): opaque
// samples take the colour, transparent ones leave dst as it is. The mask's
// /Interpolate is read from p.Interpolate, not from mask.
//
// DrawStencil returns an error wrapping [ErrBadMask] for a mask with a side
// that is not positive or too few values, and one wrapping [ErrBadClip] for a
// clip that does not fit dst. When ctx ends it returns an error wrapping
// ctx's, and dst may be partly painted.
func DrawStencil(ctx context.Context, dst *surface.Canvas, mask *Alpha, r, g, b float32, p Params) error {
	if err := mask.valid(); err != nil {
		return err
	}
	job := job{
		colour:      [3]float32{r, g, b},
		w:           mask.Width,
		h:           mask.Height,
		interpolate: p.Interpolate,
		folded:      []*Alpha{mask},
	}
	return job.run(ctx, dst, p)
}

// job is one image painting: the colour (a source, or one colour when src is
// nil), its grid, and the planes that make it transparent.
type job struct {
	src         *source
	colour      [3]float32
	w, h        int
	interpolate bool
	folded      []*Alpha
	separate    []*Alpha
	matted      bool
	matte       [3]float32
	matteIndex  int
}

func (j *job) run(ctx context.Context, dst *surface.Canvas, p Params) error {
	if err := p.checkClip(dst); err != nil {
		return err
	}
	if p.Opacity.Transparent() {
		return nil
	}
	constAlpha := p.Opacity.Alpha()
	inv, ok := p.Matrix.Invert()
	if !ok {
		// A singular matrix maps the image to a line or a point, which covers
		// no pixel centre.
		return nil
	}
	x0, y0, x1, y1 := deviceBounds(p.Matrix, image.Rectangle{Min: p.Origin, Max: p.Origin.Add(image.Pt(dst.Width, dst.Height))})
	if p.Clip != nil && !p.ClipRect.Empty() {
		// The pixels outside the clip's rectangle are clipped away.
		x0, y0 = max(x0, p.ClipRect.Min.X), max(y0, p.ClipRect.Min.Y)
		x1, y1 = min(x1, p.ClipRect.Max.X), min(y1, p.ClipRect.Max.Y)
	}
	if x0 >= x1 || y0 >= y1 {
		return nil
	}

	eux, euy := math.Abs(inv[0])+math.Abs(inv[2]), math.Abs(inv[1])+math.Abs(inv[3])
	img := newGrid(j.w, j.h, eux, euy, j.interpolate)
	sep := make([]grid, len(j.separate))
	for k, plane := range j.separate {
		sep[k] = newGrid(plane.Width, plane.Height, eux, euy, plane.Interpolate)
	}
	covers := image.Rect(x0, y0, x1, y1).Add(p.Origin)
	if img.boxed() {
		if err := j.reduce(ctx, &img, img.reach(inv, covers)); err != nil {
			return err
		}
	}
	for k, plane := range j.separate {
		if g := &sep[k]; g.boxed() {
			own := job{w: plane.Width, h: plane.Height, folded: []*Alpha{plane}}
			if err := own.reduce(ctx, g, g.reach(inv, covers)); err != nil {
				return err
			}
			j.separate[k] = own.folded[0]
		}
	}
	// An upright matrix, which almost every image has, turns neither axis into
	// the other: the taps along the width are then the same at every row, and
	// those along the height at every column.
	n := x1 - x0
	tabled := inv[1] == 0 && inv[2] == 0 && y1-y0 > 1 && n <= maxTabledColumns && n*(y1-y0) >= minTabledPixels // fits int: at most the canvas's pixels
	var cols colTaps
	if tabled {
		cols = tableColumns(inv, x0+p.Origin.X, n, y0+p.Origin.Y, &img, sep)
	}

	var xt, yt axisTaps
	for y := y0; y < y1; y++ {
		if (y-y0)%rowsPerContextCheck == 0 {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("painting an image: %w", err)
			}
		}
		cy := float64(y+p.Origin.Y) + 0.5
		if tabled {
			_, v := unitPoint(inv, float64(x0+p.Origin.X)+0.5, cy)
			if !downImage(v, float64(euy*edgeTolerance)) {
				continue
			}
			img.row(v, &yt)
			for k := range sep {
				sep[k].row(v, &cols.down[k])
			}
		}
		var clipRow []float32
		if p.Clip != nil {
			clipRow = p.clipRow(y, x0, x1)
		}
		for col := range n {
			clip := float32(1)
			if clipRow != nil {
				if clip = clipRow[col]; clip <= 0 {
					continue
				}
			}

			var u, v float64
			var across, down []tap
			if tabled {
				// A column outside the image has no taps and paints nothing.
				across, down = cols.at(0, col), yt.t[:yt.n]
			} else {
				u, v = unitPoint(inv, float64(x0+col+p.Origin.X)+0.5, cy)
				if !acrossImage(u, float64(eux*edgeTolerance)) || !downImage(v, float64(euy*edgeTolerance)) {
					continue
				}
				img.taps(u, v, &xt, &yt)
				across, down = xt.t[:xt.n], yt.t[:yt.n]
			}
			var pr, pg, pb, a float32
			for _, ty := range down {
				for _, tx := range across {
					w := ty.w * tx.w
					for _, plane := range j.folded {
						w *= plane.at(tx.i, ty.i)
					}
					if w == 0 {
						continue
					}
					a += w
					if j.src != nil {
						r, g, b := j.src.rgb(tx.i, ty.i)
						pr += float32(w * r)
						pg += float32(w * g)
						pb += float32(w * b)
					}
				}
			}
			if a <= 0 {
				continue
			}
			var r, g, b float32
			if j.src != nil {
				r, g, b = pr/a, pg/a, pb/a
			} else {
				r, g, b = j.colour[0], j.colour[1], j.colour[2]
			}

			total := a * constAlpha * clip
			for k := range sep {
				var across, down []tap
				if tabled {
					across, down = cols.at(1+k, col), cols.down[k].t[:cols.down[k].n]
				} else {
					sep[k].taps(u, v, &xt, &yt)
					across, down = xt.t[:xt.n], yt.t[:yt.n]
				}
				s := sampleAlpha(j.separate[k], across, down)
				if j.matted && k == j.matteIndex && s > 0 {
					// ISO 32000-1, 11.6.5.3: c' = m + α(c − m), so c = m + (c' − m)/α.
					// Filtering c' and α separately and dividing after keeps the
					// filter weighted by α, as c' − m is premultiplied by it.
					r = j.matte[0] + (r-j.matte[0])/s
					g = j.matte[1] + (g-j.matte[1])/s
					b = j.matte[2] + (b-j.matte[2])/s
				}
				total *= s
			}
			if total <= 0 {
				continue
			}
			total = min(total, 1)
			p := (*[4]float32)(dst.Pix[4*(y*dst.Width+x0+col):]) // fits int: a pixel of dst
			surface.Over(p, float32(clamp01(r)*total), float32(clamp01(g)*total), float32(clamp01(b)*total), total)
		}
	}
	return nil
}

// sampleAlpha filters plane with the taps of one device pixel.
func sampleAlpha(plane *Alpha, across, down []tap) float32 {
	var s float32
	for _, ty := range down {
		for _, tx := range across {
			s += float32(ty.w * tx.w * plane.at(tx.i, ty.i))
		}
	}
	return s
}

// deviceBounds returns the canvas pixel rectangle [x0, x1) × [y0, y1)
// holding the image of the unit square under m, of the canvas whose pixels
// are the device pixels canvas.
func deviceBounds(m geom.Matrix, canvas image.Rectangle) (x0, y0, x1, y1 int) {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, c := range [4]geom.Point{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}, {X: 1, Y: 1}} {
		d := m.Apply(c)
		minX, maxX = min(minX, d.X), max(maxX, d.X)
		minY, maxY = min(minY, d.Y), max(maxY, d.Y)
	}
	minX, minY, maxX, maxY = math.Floor(minX), math.Floor(minY), math.Ceil(maxX), math.Ceil(maxY)
	at, end := canvas.Min, canvas.Max
	return numeric.ClampInt(minX, at.X, end.X) - at.X, numeric.ClampInt(minY, at.Y, end.Y) - at.Y,
		numeric.ClampInt(maxX, at.X, end.X) - at.X, numeric.ClampInt(maxY, at.Y, end.Y) - at.Y
}

func clamp01(v float32) float32 {
	return min(max(v, 0), 1)
}
