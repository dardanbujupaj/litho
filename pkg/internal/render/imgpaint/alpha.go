package imgpaint

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"

	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// maxColorKeyComponents bounds the components a colour-key mask compares per
// pixel. ISO 32000-1, Annex C, Table C.1 limits a DeviceN space to 32
// colorants, the most components an image can carry, so no conforming image
// exceeds it.
const maxColorKeyComponents = 32

// Alpha is an opacity plane on a sample grid of its own: Width × Height
// values, rows top to bottom, 0 transparent and 255 opaque. It maps onto the
// unit square of the image it masks whatever its dimensions (ISO 32000-1,
// 8.9.6.3 and 11.6.5.3). Interpolate is the plane's own /Interpolate, used
// when the plane is sampled on its own grid: when that grid differs from the
// image's, and for a soft mask with a /Matte.
type Alpha struct {
	Width, Height int
	A             []uint8
	Interpolate   bool
}

// valid reports whether a describes a raster it holds the values of.
func (a *Alpha) valid() error {
	if a.Width <= 0 || a.Height <= 0 || int64(len(a.A))/int64(a.Height) < int64(a.Width) {
		return fmt.Errorf("%w: %dx%d plane holds %d values", ErrBadMask, a.Width, a.Height, len(a.A))
	}
	return nil
}

// at returns the value of sample (i, j) on 0 to 1.
func (a *Alpha) at(i, j int) float32 {
	return float32(a.A[j*a.Width+i]) * (1.0 / 255)
}

// SoftMask returns the plane of a decoded soft-mask image, its grey level
// read as opacity (ISO 32000-1, 11.6.5.3). img is the decoder's reading of the
// /SMask stream, its /Decode applied.
func SoftMask(img image.Image, interpolate bool) *Alpha {
	return greyPlane(img, interpolate, false)
}

// StencilMask returns the plane of a decoded stencil mask, whether an
// /ImageMask image painted by [DrawStencil] or the stencil an image's /Mask
// entry names. The decoder reads a stencil as DeviceGray with its /Decode
// applied, so a 0 sample paints and a 1 sample masks out (ISO 32000-1, 8.9.6.2
// and 8.9.6.3): opacity is the inverted grey level.
func StencilMask(img image.Image, interpolate bool) *Alpha {
	return greyPlane(img, interpolate, true)
}

// OwnAlpha returns the plane of the opacity a decoded image carries in its
// own samples, its alpha channel: the soft mask a JPXDecode image holds in
// its data (ISO 32000-1, 8.9.5, Table 89 /SMaskInData), which the decoder
// returns beside straight colour. It stands where an /SMask plane stands.
func OwnAlpha(img *image.NRGBA, interpolate bool) *Alpha {
	b := img.Bounds()
	out := &Alpha{Width: b.Dx(), Height: b.Dy(), A: make([]uint8, b.Dx()*b.Dy()), Interpolate: interpolate} // fits int: bounds of a decoded NRGBA in memory: 4*w*h <= len(Pix)
	for y := range out.Height {
		row := img.Pix[img.PixOffset(b.Min.X, b.Min.Y+y):]
		dst := out.A[y*out.Width:][:out.Width]
		for x := range dst {
			dst[x] = row[4*x+3]
		}
	}
	return out
}

func greyPlane(img image.Image, interpolate, invert bool) *Alpha {
	b := img.Bounds()
	out := &Alpha{Width: b.Dx(), Height: b.Dy(), A: make([]uint8, b.Dx()*b.Dy()), Interpolate: interpolate} // fits int: decoded mask, w*h <= MaxImagePixels (<= MaxInt/4) via DecodeMaskAt
	g, ok := img.(*image.Gray)
	if !ok {
		// Drawn into out.A itself: the conversion is color.GrayModel's, without
		// the allocation per sample that calling it through img.At costs.
		g = &image.Gray{Pix: out.A, Stride: out.Width, Rect: b}
		draw.Draw(g, b, img, b.Min, draw.Src)
	}
	// Capped at its length, so a row past the end of Pix panics.
	pix := g.Pix[:len(g.Pix):len(g.Pix)]
	for y, dst := 0, out.A; len(dst) > 0; y, dst = y+1, dst[out.Width:] {
		row := pix[g.PixOffset(b.Min.X, b.Min.Y+y):][:out.Width]
		if !invert {
			copy(dst, row)
			continue
		}
		for x, v := range row {
			dst[x] = 255 - v
		}
	}
	return out
}

// ColorKey returns the plane of a colour-key mask (ISO 32000-1, 8.9.6.4): a
// pixel whose every component falls inside its [min max] pair of ranges is
// masked out, any other pixel painted.
//
// data holds the image's samples as the stream's filters leave them: rows of
// width × components samples of bpc bits, each row padded to a byte (8.9.3).
// The comparison is on these raw values, before /Decode, as 8.9.6.4 states
// the ranges in the range 0 to 2^bpc − 1. An indexed image compares its
// indices. A row data does not hold is painted, as the decoder paints short
// data's missing rows rather than refusing them. maxPixels bounds width ×
// height, since both come from the file. A side that is not positive, a size
// past maxPixels, or a key [CheckColorKey] refuses is an error wrapping
// [ErrBadMask].
func ColorKey(data []byte, width, height, components, bpc int, ranges []int, maxPixels int64) (*Alpha, error) {
	if width <= 0 || height <= 0 || int64(width) > maxPixels/int64(height) {
		return nil, fmt.Errorf("%w: colour key over a %dx%d image", ErrBadMask, width, height)
	}
	if err := CheckColorKey(components, bpc, ranges); err != nil {
		return nil, err
	}
	rowBytes64 := (int64(width)*int64(components)*int64(bpc) + 7) / 8
	out := &Alpha{Width: width, Height: height, A: bytes.Repeat([]byte{255}, width*height)} // fits int: width*height <= maxPixels (MaxImagePixels), compared in int64
	rows := min(int64(height), int64(len(data))/rowBytes64)
	rowBytes := intconv.Clamp(rowBytes64)
	for y := range intconv.Clamp(rows) {
		ColorKeyRow(out.A[y*width:(y+1)*width], data[y*rowBytes:(y+1)*rowBytes], components, bpc, ranges)
	}
	return out, nil
}

// CheckColorKey reports, wrapping [ErrBadMask], a colour key [ColorKey]
// refuses for its component count, ranges or depth, whatever the image's size.
func CheckColorKey(components, bpc int, ranges []int) error {
	if components <= 0 || components > maxColorKeyComponents || len(ranges) != 2*components {
		return fmt.Errorf("%w: %d colour-key ranges for %d components", ErrBadMask, len(ranges), components)
	}
	switch bpc {
	case 1, 2, 4, 8, 16:
	default:
		// ISO 32000-1, 8.9.5.1, Table 89 permits these depths only.
		return fmt.Errorf("%w: colour key over %d bits per component", ErrBadMask, bpc)
	}
	return nil
}

// ColorKeyRow sets to 0 the opacity in dst of each pixel of row that the
// colour key masks out, as [ColorKey] does for one row, and leaves the
// others. row holds len(dst) pixels of components samples of bpc bits;
// the key is one [CheckColorKey] accepts.
func ColorKeyRow(dst, row []byte, components, bpc int, ranges []int) {
	mask := byte(1<<min(bpc, 8) - 1)
	for x := range dst {
		keyed := true
		for c := range components {
			s := x*components + c
			var v int
			switch bpc {
			case 8:
				v = int(row[s])
			case 16:
				v = int(row[2*s])<<8 | int(row[2*s+1])
			default:
				v = int(filter.BitSample(row, s, bpc, mask))
			}
			if v < ranges[2*c] || v > ranges[2*c+1] {
				keyed = false
				break
			}
		}
		if keyed {
			dst[x] = 0
		}
	}
}
