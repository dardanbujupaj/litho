package metafile

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/gotenberg/litho/pkg/internal/dib"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// decodeDIB returns the pixels of d as [dib.Bitmap.Decode] does, and those
// of the JPEG or PNG picture it embeds. Its caller has charged ctx's budget
// for the bitmap's pixels; an embedded picture is charged while it decodes
// and is copied.
func decodeDIB(ctx context.Context, d *dib.Bitmap, alpha bool) (*image.NRGBA, error) {
	data := d.Embedded()
	if data == nil {
		return d.Decode(ctx, alpha)
	}
	cfg, _, err := imagefile.DecodeConfig(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errBitmap, err)
	}
	if cfg.Width != d.Width || cfg.Height != d.Height {
		return nil, fmt.Errorf("%w: an embedded picture of another size than its header", errBitmap)
	}
	img, err := imagefile.Decode(ctx, data)
	if err != nil {
		if limits.Stops(err) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", errBitmap, err)
	}
	defer typeset.ReleaseImage(ctx, img)
	b := img.Bounds()
	if b.Dx() != d.Width || b.Dy() != d.Height {
		return nil, fmt.Errorf("%w: an embedded picture of another size than its header", errBitmap)
	}
	out := image.NewNRGBA(image.Rect(0, 0, d.Width, d.Height))
	for y := range d.Height {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := range d.Width {
			out.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out, nil
}

// pixelOps are what a record changes in a bitmap's pixels: invert inverts
// the colours, for the NOTSRCCOPY raster operation; alpha reads the fourth
// byte of 32-bit pixels as a premultiplied alpha; key, when set, is a
// ColorRef whose pixels draw nothing; mono, when set, holds the colours of
// the 0 bits and the 1 bits of a monochrome bitmap.
type pixelOps struct {
	invert, alpha bool
	key           *uint32
	mono          *[2]typeset.Color
}

// bitmapPictures bounds the pixels one picture's bitmaps decode to in all,
// as a multiple of [models.Limits.MaxImagePixels], which bounds each.
// Anti-DoS guard of CPU time, not spec-mandated: a record of 128 bytes
// holds a run-length encoded bitmap of a whole MaxImagePixels, half a
// second to decode, and a file holds as many as fit it. Bitmaps that are
// not compressed never reach it under the default limits: 16 MiB of 1-bit
// samples are 134 million pixels, against 400 million. Past it the
// conversion fails, and the caller raises MaxImagePixels.
const bitmapPictures = 4

// rgb8 returns the opaque colour c, whose channels are of 8 bits
// ([colorRef]).
func rgb8(c typeset.Color) color.NRGBA {
	return color.NRGBA{R: uint8(math.Round(c.R * 255)), G: uint8(math.Round(c.G * 255)), B: uint8(math.Round(c.B * 255)), A: 255}
}

// takePixels counts the pixels of a bitmap of w by h against
// [bitmapPictures], failing past it.
func (p *player) takePixels(w, h int) error {
	limit := limits.BudgetFrom(p.ctx).Limits().MaxImagePixels
	if limit <= 0 {
		limit = limits.DefaultMaxImagePixels
	}
	n := int64(w) * int64(h)
	if n > bitmapPictures*limit-p.pixels {
		return fmt.Errorf("%w: the bitmaps of one picture, past %d pixels in all", limits.ErrPictureTooLarge, bitmapPictures*limit)
	}
	p.pixels += n
	return nil
}

// bitmap decodes the bitmap of a record and encodes the part of it the
// source rectangle src selects (whole when src is nil), its pixels charged
// to the conversion's budget and checked against its picture cap, nil
// when src selects nothing. A bitmap past that cap, or past
// [bitmapPictures] with those before it, ends the conversion.
func (p *player) bitmap(bmi, bits []byte, usage uint32, src *image.Rectangle, ops pixelOps) (*typeset.ImageSource, error) {
	d, err := dib.Parse(bmi, bits, usage)
	if err != nil {
		return nil, err
	}
	if ops.mono != nil {
		d.SetColors(rgb8(ops.mono[0]), rgb8(ops.mono[1]))
	} else if _, ok := d.Model().(color.Palette); ok && usage != 0 {
		p.approximated("a bitmap coloured by palette indices is drawn in greys")
	}
	mem := limits.BudgetFrom(p.ctx)
	charged, err := mem.ChargePicture(d.Width, d.Height, color.NRGBAModel)
	if err != nil {
		return nil, mem.RefusePicture(err)
	}
	if err := p.takePixels(d.Width, d.Height); err != nil {
		mem.Release(charged)
		return nil, mem.RefusePicture(err)
	}
	img, err := decodeDIB(p.ctx, d, ops.alpha)
	if err != nil {
		mem.Release(charged)
		return nil, err
	}
	var sub image.Image = img
	if src != nil {
		r := src.Intersect(img.Bounds())
		if r.Empty() {
			mem.Release(charged)
			return nil, nil
		}
		if r != img.Bounds() {
			s, ok := img.SubImage(r).(*image.NRGBA)
			if ok {
				sub = s
				mem.Release(charged - int64(r.Dx())*int64(r.Dy())*limits.PixelCost(color.NRGBAModel))
			}
		}
	}
	if ops.invert || ops.key != nil {
		s := sub.(*image.NRGBA) //nolint:forcetypeassert // decode and SubImage of an *image.NRGBA return one
		b := s.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			if err := p.ctx.Err(); err != nil {
				typeset.ReleaseImage(p.ctx, sub)
				return nil, err
			}
			row := s.Pix[s.PixOffset(b.Min.X, y) : s.PixOffset(b.Max.X-1, y)+4]
			for i := 0; i < len(row); i += 4 {
				if ops.key != nil && uint32(row[i])|uint32(row[i+1])<<8|uint32(row[i+2])<<16 == *ops.key {
					row[i+3] = 0
				}
				if ops.invert {
					row[i], row[i+1], row[i+2] = 255-row[i], 255-row[i+1], 255-row[i+2]
				}
			}
		}
	}
	return typeset.EncodeImage(p.ctx, sub)
}
