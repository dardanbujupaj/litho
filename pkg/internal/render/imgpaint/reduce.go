package imgpaint

import (
	"context"
	"fmt"
	"image"
	"math"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// boxSide returns how many samples of an axis of size samples one box averages
// before the axis is filtered, for a footprint of extent samples: the fewest
// that leave the footprint maxBoxTaps boxes at most.
func boxSide(extent float64, size int) int {
	return numeric.ClampInt(math.Ceil(extent/maxBoxTaps), 1, size)
}

// boxed reports whether g is a grid of boxes, each the average of more than one
// sample.
func (g *grid) boxed() bool { return g.kx > 1 || g.ky > 1 }

// reach returns the samples of g the taps of the device pixels d can name, inv
// mapping the device to the unit square.
func (g *grid) reach(inv geom.Matrix, d image.Rectangle) image.Rectangle {
	u0, u1, v0, v1 := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, c := range [4]image.Point{d.Min, {X: d.Max.X, Y: d.Min.Y}, {X: d.Min.X, Y: d.Max.Y}, d.Max} {
		u, v := unitPoint(inv, float64(c.X), float64(c.Y))
		u0, u1 = min(u0, u), max(u1, u)
		v0, v1 = min(v0, v), max(v1, v)
	}
	// The unit square bounds the footprints' centres, and one sample more on
	// each side absorbs the rounding of the taps.
	low := func(at, scale, extent float64, size int) int {
		return clampIndex(math.Floor(float64(max(at, 0)*scale)-float64(extent/2)-1), size)
	}
	high := func(at, scale, extent float64, size int) int {
		return clampIndex(math.Ceil(float64(min(at, 1)*scale)+float64(extent/2)+1), size) + 1
	}
	return image.Rect(low(u0, g.sx, g.ex, g.w), low(1-v1, g.sy, g.ey, g.h),
		high(u1, g.sx, g.ex, g.w), high(1-v0, g.sy, g.ey, g.h))
}

// reduce replaces the colour and the folded planes of j by their averages over
// the boxes of g, those inside at: the colour weighed by the planes, which
// become one. It reads each sample once, so a drawing costs the samples it
// covers however few pixels show them, and none is left out.
func (j *job) reduce(ctx context.Context, g *grid, at image.Rectangle) error {
	var src *source
	if j.src != nil {
		src = &source{ch: j.src.ch, stride: g.w * j.src.ch, pix: make([]uint8, g.w*g.h*j.src.ch)} // fits int: at most the samples of the image
	}
	var plane *Alpha
	full := uint64(1)
	if len(j.folded) > 0 {
		plane = &Alpha{Width: g.w, Height: g.h, A: make([]uint8, g.w*g.h)} // fits int: at most the samples of the plane
		for range j.folded {
			full *= 255
		}
	}
	// A sum holds the 2^30 samples an image has at most, each a colour under two
	// planes, below 2^24.
	sums := make([][3]uint64, at.Dx())
	weights := make([]uint64, at.Dx())
	for by := at.Min.Y; by < at.Max.Y; by++ {
		clear(sums)
		clear(weights)
		top, bottom := by*g.ky, min(by*g.ky+g.ky, j.h) // fits int: rows of the image, and one box
		for y := top; y < bottom; y++ {
			if (y-top)%rowsPerContextCheck == 0 {
				if err := ctx.Err(); err != nil {
					return fmt.Errorf("reducing an image: %w", err)
				}
			}
			j.addRow(y, at.Min.X*g.kx, g.kx, sums, weights) // fits int: a column of the image
		}
		for k, w := range weights {
			o := by*g.w + at.Min.X + k // fits int: a box of g
			if plane != nil {
				across := min(g.kx, j.w-(at.Min.X+k)*g.kx)      // fits int: a column of the image
				n := uint64(bottom-top) * uint64(across) * full //nolint:gosec // G115: a box has at least one sample.
				plane.A[o] = uint8((255*w + n/2) / n)           //nolint:gosec // G115: an average of weights of at most full.
			}
			if src == nil || w == 0 {
				continue
			}
			for c := range min(src.ch, 3) {
				src.pix[o*src.ch+c] = uint8((sums[k][c] + w/2) / w) //nolint:gosec // G115: an average of 8-bit values.
			}
		}
	}
	if src != nil {
		j.src = src
	}
	if plane != nil {
		j.folded = []*Alpha{plane}
	}
	return nil
}

// addRow adds the samples of row y, from column left on, to the boxes of k
// columns whose sums are sums: what the folded planes weigh them to weights, and
// their colour under that weight to sums.
func (j *job) addRow(y, left, k int, sums [][3]uint64, weights []uint64) {
	weights = weights[:len(sums)]
	if len(j.folded) > 0 {
		for i := range sums {
			at := left + i*k                                            // fits int: a column of the image
			weights[i] += j.addWeighed(y, at, min(at+k, j.w), &sums[i]) // fits int: a column of the image, and one box
		}
		return
	}
	row := j.src.pix[y*j.src.stride:][:j.w*j.src.ch] // fits int: a row of the image
	row = row[left*j.src.ch:]                        // fits int: a column of the image
	if j.src.ch == 1 {
		for i := range sums {
			box := row[:min(k, len(row))]
			row = row[len(box):]
			var s uint64
			for _, v := range box {
				s += uint64(v)
			}
			sums[i][0] += s
			weights[i] += uint64(len(box))
		}
		return
	}
	for i := range sums {
		box := row[:min(4*k, len(row))] // fits int: at most a row of the image
		row = row[len(box):]
		weights[i] += uint64(len(box) / 4)
		var r, g, b uint64
		for ; len(box) >= 4; box = box[4:] {
			r += uint64(box[0])
			g += uint64(box[1])
			b += uint64(box[2])
		}
		sums[i][0] += r
		sums[i][1] += g
		sums[i][2] += b
	}
}

// addWeighed adds the samples [left, right) of row y to a box: their colour under
// the weight the folded planes give them to sum. It returns those weights.
func (j *job) addWeighed(y, left, right int, sum *[3]uint64) uint64 {
	var weight uint64
	for x := left; x < right; x++ {
		w := uint64(1)
		for _, p := range j.folded {
			w *= uint64(p.A[y*p.Width+x]) // fits int: a sample of the plane
		}
		if w == 0 {
			continue
		}
		weight += w
		if j.src == nil {
			continue
		}
		px := j.src.pix[y*j.src.stride+x*j.src.ch:] // fits int: a sample of the image
		for c := range min(j.src.ch, 3) {
			sum[c] += w * uint64(px[c])
		}
	}
	return weight
}
