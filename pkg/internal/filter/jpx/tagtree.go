package jpx

// tagTree decodes a two-dimensional array of non-negative integers coded as a
// tag tree (T.800, B.10.2). Each node records the lower bound established so
// far for its value, and whether that bound is the value.
type tagTree struct {
	// levels holds the tree from the leaves up: level l is ceil(w/2^l) by
	// ceil(h/2^l), and the last level is the single root.
	levels []tagLevel
}

// tagLevel is one level of a tag tree.
type tagLevel struct {
	w int
	// nodes holds one int a node: the lower bound of its value while that is
	// open, and the complement of the value, which is negative, once known.
	nodes []int
}

// newTagTrees returns two tag trees over w x h leaves, their levels in one array
// and the nodes above all their leaves in another, so that a tree costs few
// allocations however deep it is. The leaves of a tree have an array of their
// own: with them in the shared one, some sizes round up to a larger allocation.
// Each level is cut to its own length, so an index past it fails rather than
// reach the next one.
func newTagTrees(w, h int) [2]tagTree {
	depth, above := 1, 0
	for lw, lh := w, h; lw > 1 || lh > 1; depth++ {
		lw, lh = (lw+1)/2, (lh+1)/2
		above += lw * lh // fits int: the levels above add about as much as the leaves at most, and w*h <= maxCodeBlocks, charged by the caller
	}
	var trees [2]tagTree
	levels := make([]tagLevel, len(trees)*depth) // fits int: depth is a bit count
	upper := make([]int, len(trees)*above)       // fits int: above is about w*h at most
	for i := range trees {
		t := &trees[i]
		t.levels, levels = levels[:depth:depth], levels[depth:]
		t.levels[0] = tagLevel{w: w, nodes: make([]int, w*h)} // fits int: w*h <= maxCodeBlocks, charged by the caller
		lw, lh := w, h
		for l := 1; l < depth; l++ {
			lw, lh = (lw+1)/2, (lh+1)/2
			size := lw * lh // fits int: no level is larger than the leaves
			t.levels[l] = tagLevel{w: lw, nodes: upper[:size:size]}
			upper = upper[size:]
		}
	}
	return trees
}

// bitSource supplies the bits of a packet header.
type bitSource interface {
	bit() (int, error)
}

// decode reports whether the value of leaf (x, y) is below threshold, reading
// from src only the bits T.800, B.10.2 says are needed to answer: questions
// about nodes on the leaf's path that earlier calls answered are not coded
// again. Each 0 bit raises the node's bound by one and a 1 bit fixes its value
// at the bound; a node's value is at least its parent's.
func (t *tagTree) decode(src bitSource, x, y, threshold int) (int, bool, error) {
	low := 0
	for l := len(t.levels) - 1; l >= 0; l-- {
		lv := &t.levels[l]
		n := &lv.nodes[(y>>l)*lv.w+x>>l]
		// A known value is already at least its parent's.
		if *n >= 0 {
			*n = max(*n, low)
		}
		for *n >= 0 && *n < threshold {
			b, err := src.bit()
			if err != nil {
				return 0, false, err
			}
			if b == 1 {
				*n = ^*n
			} else {
				*n++
			}
		}
		if *n >= 0 || ^*n >= threshold {
			return 0, false, nil
		}
		low = ^*n
	}
	return low, true, nil
}
