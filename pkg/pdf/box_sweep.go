package pdf

import (
	"context"
	"image"
)

// boxSum adds up the rectangles that hold a pixel: how many they are, and over
// them the two halves of their owner's number, high and low, and the squares of
// both.
type boxSum struct {
	count, high, low, squares int64
}

// ownerHalf is how many bits the low half of the number of an owner has. A page
// shows 1<<24 glyphs at the most ([limits.MaxPageGlyphs]), so the squares of the
// halves are under 1<<25 together, and the sums of a page fit.
const ownerHalf = 12

// boxOf returns the sum of one rectangle of owner.
func boxOf(owner int) boxSum {
	high, low := int64(owner>>ownerHalf), int64(owner&(1<<ownerHalf-1))
	return boxSum{1, high, low, high*high + low*low}
}

// plus returns the sum of the rectangles of a and b.
func (a boxSum) plus(b boxSum) boxSum {
	return boxSum{a.count + b.count, a.high + b.high, a.low + b.low, a.squares + b.squares}
}

// minus returns the sum of the rectangles of a that are not of b.
func (a boxSum) minus(b boxSum) boxSum {
	return boxSum{a.count - b.count, a.high - b.high, a.low - b.low, a.squares - b.squares}
}

const (
	// noOwner stands for the owner of a pixel no rectangle holds, and
	// manyOwners for that of one the rectangles of several hold.
	noOwner    = -1
	manyOwners = -2
)

// owner returns the one owner of the rectangles of a, [manyOwners] or
// [noOwner]. Numbers are all their mean when their squares add up to that of
// the mean as many times, and to more otherwise.
func (a boxSum) owner() int {
	if a.count == 0 {
		return noOwner
	}
	high, low := a.high/a.count, a.low/a.count
	if high*a.count != a.high || low*a.count != a.low || (high*high+low*low)*a.count != a.squares {
		return manyOwners
	}
	return int(high<<ownerHalf | low) // fits int: the number one was given
}

// sweepBoxes calls visit with the pixels rects hold, row by row, in stretches
// from left to right as wide as they have one owner: owners holds that of each
// rectangle, from 0 up, and visit receives it, or [manyOwners] where those of
// several overlap.
//
// A rectangle enters the sums of its columns at its first row and leaves them
// after its last, so the cost is that of the rectangles and of the pixels of
// the box around them, however many hold a pixel.
func sweepBoxes(ctx context.Context, rects []image.Rectangle, owners []int, visit func(y, left, right, owner int)) error {
	var around image.Rectangle
	for _, r := range rects {
		around = around.Union(r)
	}
	if around.Empty() {
		return nil
	}
	// The rectangles that start at a row are a list: firstIn holds its first,
	// and nextIn, for each rectangle, the one after it, both counted from 1.
	// Those a row is the first past are another.
	firstIn, firstOut := make([]int, around.Dy()+1), make([]int, around.Dy()+1)
	nextIn, nextOut := make([]int, len(rects)), make([]int, len(rects))
	for i, r := range rects {
		if !r.Empty() {
			top, bottom := &firstIn[r.Min.Y-around.Min.Y], &firstOut[r.Max.Y-around.Min.Y]
			nextIn[i], *top = *top, i+1
			nextOut[i], *bottom = *bottom, i+1
		}
	}
	type stretch struct{ left, right, owner int }
	var row []stretch
	// steps holds, for each column, the sum of the rectangles of the row that
	// start there less that of those it is the first past.
	steps := make([]boxSum, around.Dx()+1)
	for y := range around.Dy() {
		if y%100 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		for i := firstIn[y]; i > 0; i = nextIn[i-1] {
			left, right := &steps[rects[i-1].Min.X-around.Min.X], &steps[rects[i-1].Max.X-around.Min.X]
			box := boxOf(owners[i-1])
			*left, *right = left.plus(box), right.minus(box)
		}
		for i := firstOut[y]; i > 0; i = nextOut[i-1] {
			left, right := &steps[rects[i-1].Min.X-around.Min.X], &steps[rects[i-1].Max.X-around.Min.X]
			box := boxOf(owners[i-1])
			*left, *right = left.minus(box), right.plus(box)
		}
		if firstIn[y] > 0 || firstOut[y] > 0 {
			row = row[:0]
			var sum boxSum
			left, owner := 0, noOwner
			for x, step := range steps {
				if step == (boxSum{}) {
					continue
				}
				sum = sum.plus(step)
				if next := sum.owner(); next != owner {
					if owner != noOwner {
						row = append(row, stretch{around.Min.X + left, around.Min.X + x, owner})
					}
					left, owner = x, next
				}
			}
		}
		for _, s := range row {
			visit(around.Min.Y+y, s.left, s.right, s.owner)
		}
	}
	return nil
}
