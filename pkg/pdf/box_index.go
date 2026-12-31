package pdf

import (
	"cmp"
	"math"
	"math/bits"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// boxIndex finds boxes [minX minY maxX maxY] by where they lie, among those
// added so far: a k-d tree over the four sides of the boxes. The tree is laid
// out for every box from the start, and each part of it holds the bounds of its
// boxes added so far, so a search passes over the parts that hold none for it.
//
// A box is known by its number, its place in boxes. Not safe for concurrent use
// while boxes are added.
type boxIndex struct {
	boxes [][4]float64
	// order holds the numbers of the boxes in the order of the tree, whose
	// parts are its halves, the halves of those, and so on, and leaf is the
	// smallest part each number is in.
	order, leaf []int
	// parts holds the tree by levels, the two halves of part k at 2k+1 and
	// 2k+2, down to parts of [boxIndexLeaf] boxes at the most.
	parts []boxPart
	// has marks the boxes added, and first is how many of them
	// [boxIndex.addTo] went through, those numbered below it.
	has   []bool
	first int
}

// boxPart is what a part of the tree of a [boxIndex] holds so far: the bounds
// of its boxes and the lowest of their numbers.
type boxPart struct {
	bounds [4]float64
	first  int
}

// boxIndexLeaf is how many boxes a part of a [boxIndex] holds before it is
// halved. Not spec-mandated: so few are compared faster than they are parted.
const boxIndexLeaf = 8

// boxIndexBytes is about what a [boxIndex] holds for each of its boxes: the box,
// its number and part in the tree, its mark, and its share of the parts, of 40
// bytes each, one for two boxes at the most.
const boxIndexBytes = 32 + 2*8 + 1 + 40/2

// emptyBounds holds nothing: every box widens it.
var emptyBounds = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}

// newBoxIndex returns an index of boxes, none of them added. It keeps the slice.
func newBoxIndex(boxes [][4]float64) *boxIndex {
	n, levels := len(boxes), 0
	for size := n; size > boxIndexLeaf; size = (size + 1) / 2 {
		levels++
	}
	x := &boxIndex{boxes: boxes, order: make([]int, n), leaf: make([]int, n), parts: emptyParts(2<<levels-1, n), has: make([]bool, n)}
	for i := range x.order {
		x.order[i] = i
	}
	x.halve(0, 0, n, 0)
	return x
}

// emptied returns an index of the boxes of x, none of them added, that shares
// the layout of its tree.
func (x *boxIndex) emptied() *boxIndex {
	n := len(x.boxes)
	return &boxIndex{boxes: x.boxes, order: x.order, leaf: x.leaf, parts: emptyParts(len(x.parts), n), has: make([]bool, n)}
}

// emptyParts returns count parts of a tree of n boxes, none of them added.
func emptyParts(count, n int) []boxPart {
	parts := make([]boxPart, count)
	for k := range parts {
		parts[k] = boxPart{bounds: emptyBounds, first: n}
	}
	return parts
}

// halve orders the boxes from lo to hi, those of part k, so that the first half
// has the lower sides: the left ones, the bottom ones, the right ones and the
// top ones in turn, level after level.
func (x *boxIndex) halve(k, lo, hi, side int) {
	if x.isLeaf(k) {
		for _, i := range x.order[lo:hi] {
			x.leaf[i] = k
		}
		return
	}
	mid := (lo + hi) / 2
	x.placeMiddle(lo, hi, mid, side)
	x.halve(2*k+1, lo, mid, (side+1)%4)
	x.halve(2*k+2, mid, hi, (side+1)%4)
}

// isLeaf reports a part that is not halved.
func (x *boxIndex) isLeaf(k int) bool {
	return k >= len(x.parts)/2
}

// placeMiddle orders the boxes from lo to hi around the one at mid: none before
// it has a higher side, none after it a lower one. It parts them around a pivot
// until mid is in place, and sorts what is left when the pivots of a crafted
// file part them badly.
func (x *boxIndex) placeMiddle(lo, hi, mid, side int) {
	at := func(p int) float64 { return x.boxes[x.order[p]][side] }
	for rounds := 2 * bits.Len(uint(hi-lo)); hi-lo > 1; rounds-- { // fits uint: hi is past lo
		if rounds == 0 {
			slices.SortFunc(x.order[lo:hi], func(a, b int) int { return cmp.Compare(x.boxes[a][side], x.boxes[b][side]) })
			return
		}
		a, b, c := at(lo), at((lo+hi)/2), at(hi-1)
		pivot := max(min(a, b), min(max(a, b), c))
		below, above := lo, hi
		for p := lo; p < above; {
			switch v := at(p); {
			case v < pivot:
				x.order[p], x.order[below] = x.order[below], x.order[p]
				below++
				p++
			case v > pivot:
				above--
				x.order[p], x.order[above] = x.order[above], x.order[p]
			default:
				p++
			}
		}
		switch {
		case mid < below:
			hi = below
		case mid >= above:
			lo = above
		default:
			return
		}
	}
}

// addTo adds the boxes numbered below n.
func (x *boxIndex) addTo(n int) {
	for ; x.first < n; x.first++ {
		x.add(x.first)
	}
}

// add adds the box numbered i.
func (x *boxIndex) add(i int) {
	x.has[i] = true
	box := &x.boxes[i]
	// A part that holds the box already lies in others that do.
	for k := x.leaf[i]; x.parts[k].widen(box, i) && k > 0; {
		k = (k - 1) / 2
	}
}

// widen makes the bounds of p hold box, numbered number, and reports whether
// they did not already. A comparison with NaN is false, so a side that is no
// number widens nothing, and no search finds a box by it.
func (p *boxPart) widen(box *[4]float64, number int) bool {
	wider := false
	if number < p.first {
		p.first, wider = number, true
	}
	if box[0] < p.bounds[0] {
		p.bounds[0], wider = box[0], true
	}
	if box[1] < p.bounds[1] {
		p.bounds[1], wider = box[1], true
	}
	if box[2] > p.bounds[2] {
		p.bounds[2], wider = box[2], true
	}
	if box[3] > p.bounds[3] {
		p.bounds[3], wider = box[3], true
	}
	return wider
}

// any reports whether holds is true of a box added. What is true of a box must
// be true of every box around it, as sharing area with another box is.
func (x *boxIndex) any(holds func(box [4]float64) bool) bool {
	return x.anyIn(0, 0, len(x.order), holds)
}

// anyIn is [boxIndex.any] for part k, the boxes from lo to hi.
func (x *boxIndex) anyIn(k, lo, hi int, holds func(box [4]float64) bool) bool {
	if !holds(x.parts[k].bounds) {
		return false
	}
	if x.isLeaf(k) {
		for _, i := range x.order[lo:hi] {
			if x.has[i] && holds(x.boxes[i]) {
				return true
			}
		}
		return false
	}
	mid := (lo + hi) / 2
	return x.anyIn(2*k+1, lo, mid, holds) || x.anyIn(2*k+2, mid, hi, holds)
}

// each calls visit with the number of each box added that holds is true of, as
// [boxIndex.any] asks it, until visit returns false, and reports whether it
// never did.
func (x *boxIndex) each(holds func(box [4]float64) bool, visit func(i int) bool) bool {
	return x.eachIn(0, 0, len(x.order), holds, visit)
}

// eachIn is [boxIndex.each] for part k, the boxes from lo to hi.
func (x *boxIndex) eachIn(k, lo, hi int, holds func(box [4]float64) bool, visit func(i int) bool) bool {
	if !holds(x.parts[k].bounds) {
		return true
	}
	if x.isLeaf(k) {
		for _, i := range x.order[lo:hi] {
			if x.has[i] && holds(x.boxes[i]) && !visit(i) {
				return false
			}
		}
		return true
	}
	mid := (lo + hi) / 2
	return x.eachIn(2*k+1, lo, mid, holds, visit) && x.eachIn(2*k+2, mid, hi, holds, visit)
}

// boxDistance is how far p lies from a box, the sum of its distances along x
// and y, infinite when one of them passes reach or is no number.
func boxDistance(p geom.Point, box *[4]float64, reach float64) float64 {
	dx, dy := max(box[0]-p.X, p.X-box[2], 0), max(box[1]-p.Y, p.Y-box[3], 0)
	if dx <= reach && dy <= reach {
		return dx + dy
	}
	return math.Inf(1)
}

// nearestBox is what [boxIndex.nearest] found so far.
type nearestBox struct {
	number   int
	distance float64
}

// nearer reports that a box or a part at distance, first its lowest number,
// may stand before n: nearer, or as near and with a lower number.
func (n nearestBox) nearer(distance float64, first int) bool {
	return distance < n.distance || distance == n.distance && first < n.number
}

// nearest returns the number of the box added that lies nearest p, within
// reach of it along x and along y, the lowest of those as near, or false when
// none does.
func (x *boxIndex) nearest(p geom.Point, reach float64) (int, bool) {
	best := nearestBox{distance: math.Inf(1)}
	if d := boxDistance(p, &x.parts[0].bounds, reach); best.nearer(d, x.parts[0].first) {
		x.nearestIn(0, 0, len(x.order), p, reach, &best)
	}
	return best.number, !math.IsInf(best.distance, 1)
}

// nearestIn is [boxIndex.nearest] for part k, the boxes from lo to hi, when
// best may be bettered there.
func (x *boxIndex) nearestIn(k, lo, hi int, p geom.Point, reach float64, best *nearestBox) {
	if x.isLeaf(k) {
		for _, i := range x.order[lo:hi] {
			if !x.has[i] {
				continue
			}
			if d := boxDistance(p, &x.boxes[i], reach); best.nearer(d, i) {
				*best = nearestBox{number: i, distance: d}
			}
		}
		return
	}
	mid := (lo + hi) / 2
	low, high := &x.parts[2*k+1], &x.parts[2*k+2]
	dl, dh := boxDistance(p, &low.bounds, reach), boxDistance(p, &high.bounds, reach)
	if dl <= dh && best.nearer(dl, low.first) {
		x.nearestIn(2*k+1, lo, mid, p, reach, best)
	}
	if best.nearer(dh, high.first) {
		x.nearestIn(2*k+2, mid, hi, p, reach, best)
	}
	if dl > dh && best.nearer(dl, low.first) {
		x.nearestIn(2*k+1, lo, mid, p, reach, best)
	}
}
