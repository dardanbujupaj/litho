package metafile

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/gotenberg/litho/pkg/internal/dib"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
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

// takePixels counts n pixels of a bitmap against [bitmapPictures], failing
// past it.
func (p *player) takePixels(n int64) error {
	limit := limits.BudgetFrom(p.ctx).Limits().MaxImagePixels
	if limit <= 0 {
		limit = limits.DefaultMaxImagePixels
	}
	if n > bitmapPictures*limit-p.pixels {
		return fmt.Errorf("%w: the bitmaps of one picture, past %d pixels in all", limits.ErrPictureTooLarge, bitmapPictures*limit)
	}
	p.pixels += n
	return nil
}

// bitmapKey tells the bitmaps the records of a picture draw apart: a digest
// of the header and the samples, and all that changes what is encoded of
// them, as [player.bitmap] takes it. An option left out is its zero value.
type bitmapKey struct {
	sum                     [sha256.Size]byte
	usage, key              uint32
	src                     image.Rectangle
	mono                    [2]typeset.Color
	whole, invert, alpha    bool
	hasColorKey, monochrome bool
}

// drawnBitmap is a bitmap encoded, nil when its record selects nothing of
// it, and the pixels it was decoded from.
type drawnBitmap struct {
	source *typeset.ImageSource
	pixels int64
}

// bitmapKeyOf returns the key of a call of [player.bitmap].
func bitmapKeyOf(bmi, bits []byte, usage uint32, src *image.Rectangle, ops pixelOps) bitmapKey {
	k := bitmapKey{
		usage: usage, whole: src == nil, invert: ops.invert, alpha: ops.alpha,
		hasColorKey: ops.key != nil, monochrome: ops.mono != nil,
	}
	if src != nil {
		k.src = *src
	}
	if ops.key != nil {
		k.key = *ops.key
	}
	if ops.mono != nil {
		k.mono = *ops.mono
	}
	h := sha256.New()
	h.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(bmi)))) // a hash's Write never fails
	h.Write(bmi)
	h.Write(bits)
	h.Sum(k.sum[:0])
	return k
}

// bitmap returns the bitmap of a record as [player.encodeBitmap] does,
// decoded and encoded once however many records draw it. Each record counts
// its pixels against [bitmapPictures], as a reader paints them each time.
func (p *player) bitmap(bmi, bits []byte, usage uint32, src *image.Rectangle, ops pixelOps) (*typeset.ImageSource, error) {
	k := bitmapKeyOf(bmi, bits, usage, src, ops)
	if b, ok := p.bitmaps[k]; ok {
		if err := p.takePixels(b.pixels); err != nil {
			return nil, limits.BudgetFrom(p.ctx).RefusePicture(err)
		}
		return b.source, nil
	}
	before := p.pixels
	img, err := p.encodeBitmap(bmi, bits, usage, src, ops)
	if err != nil {
		return nil, err
	}
	if p.bitmaps == nil {
		p.bitmaps = map[bitmapKey]drawnBitmap{}
	}
	p.bitmaps[k] = drawnBitmap{source: img, pixels: p.pixels - before}
	return img, nil
}

// encodeBitmap decodes the bitmap of a record and encodes the part of it the
// source rectangle src selects (whole when src is nil), its pixels charged
// to the conversion's budget and checked against its picture cap, nil
// when src selects nothing. A bitmap past that cap, or past
// [bitmapPictures] with those before it, ends the conversion.
func (p *player) encodeBitmap(bmi, bits []byte, usage uint32, src *image.Rectangle, ops pixelOps) (*typeset.ImageSource, error) {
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
	if err := p.takePixels(int64(d.Width) * int64(d.Height)); err != nil {
		mem.Release(charged)
		return nil, mem.RefusePicture(err)
	}
	img, err := decodeDIB(p.ctx, d, ops.alpha)
	if err != nil {
		mem.Release(charged)
		return nil, err
	}
	if d.Partial() {
		p.warn(warn.PictureUnreadable, warn.Omitted, "a bitmap is drawn in part: its data is damaged or ends early")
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
