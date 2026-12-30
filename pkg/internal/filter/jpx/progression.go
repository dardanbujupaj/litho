package jpx

import (
	"container/heap"
	"context"
	"fmt"
	"slices"
)

// maxSkips bounds the components of resolution levels the progressions of an
// image capped at [DefaultMaxSamples] or under pass over because an earlier
// volume read their packets already, each tile taking an equal share of it and
// at least minTileSkips; a larger cap raises it in proportion
// ([Image.newBlockBudget]). It is an anti-DoS guard, not spec-mandated: every
// packet read costs at least a byte of data, but what is passed over costs
// none, and a POC marker segment of some seven thousand volumes over 16 384
// components, which the tiles share, would pass over trillions. 2^26 take under
// a second.
//
// # Corpus evidence
//
//   - All corpora: no tile passes over more than 34 of them, the count a
//     volume starts from at 33 levels ([progression.walked]).
const (
	maxSkips     = 1 << 26
	minTileSkips = 1 << 12
)

// Progression orders, T.800 Table A.16.
const (
	orderLRCP = 0
	orderRLCP = 1
	orderRPCL = 2
	orderPCRL = 3
)

// packetSlot names one packet: its layer, resolution level, component and
// precinct.
type packetSlot struct {
	layer, r, c int
	p           *precinct
}

// progression walks the packets of one tile in the order of its progression
// volumes (T.800, B.12), handing each packet not yet read to visit.
type progression struct {
	// ctx is the context of the decode call the walk is built for. The walk
	// does not outlive it.
	ctx   context.Context
	comps []tileComponent
	// dx and dy hold each component's sample separation, and tx0 and ty0 the
	// tile's origin on the reference grid, for the position orders.
	dx, dy   []int
	tx0, ty0 int
	visit    func(packetSlot) error
	// steps counts the packets read and the components passed over, to look at
	// ctx now and then, and skips the latter alone, against maxSkips.
	steps, skips, maxSkips int
	// holders lists, for each resolution level, the components that have
	// precincts there, in ascending order. live is walked's buffer, and unread
	// the one its components are listed in. index builds them once a tile.
	holders [][]int
	live    []levelComps
	unread  []int
}

// levelComps names the components of one progression volume that have
// packets to read at resolution level r, and the first layer one of them lacks.
type levelComps struct {
	r     int
	comps []int
	layer int
}

// step counts one packet or component and checks for cancellation now and
// then.
func (w *progression) step() error {
	if w.steps++; w.steps%1024 == 0 {
		return w.ctx.Err()
	}
	return nil
}

// skip counts n components or levels a volume passes over against maxSkips.
func (w *progression) skip(n int) error {
	if w.skips += n; w.skips > w.maxSkips {
		return fmt.Errorf("%w: progression volumes repeat more than %d components", ErrTooLarge, w.maxSkips)
	}
	return w.step()
}

// read reads the packet of layer from precinct k of resolution level r of
// component c.
func (w *progression) read(layer, r, c, k int) error {
	if err := w.step(); err != nil {
		return err
	}
	return w.visit(packetSlot{layer: layer, r: r, c: c, p: &w.comps[c].resolutions[r].precincts[k]})
}

// levels returns the number of resolution levels of component c.
func (w *progression) levels(c int) int {
	return len(w.comps[c].resolutions)
}

// index fills holders from the tile's components.
func (w *progression) index() {
	levels := 0
	for c := range w.comps {
		levels = max(levels, w.levels(c))
	}
	n := len(w.comps)
	all := make([]int, levels*n) // fits int: at most maxComponents * (maxLevels+1)
	w.holders = make([][]int, levels)
	for r := range w.holders {
		w.holders[r] = all[r*n : r*n : (r+1)*n]
	}
	for c := range w.comps {
		for r := range w.comps[c].resolutions {
			if len(w.comps[c].resolutions[r].precincts) > 0 {
				w.holders[r] = append(w.holders[r], c)
			}
		}
	}
	w.live = make([]levelComps, 0, levels)
	w.unread = make([]int, 0, len(all))
}

// walked returns the resolution levels of volume v at which a component of v
// has packets to read, lowest first, each with those components. T.800, B.12.2
// says the packets an earlier volume covered are not repeated, and a volume
// covers the same layers of every precinct of a component at a level, so what
// it returns gives the volume at least one packet each. The result holds until
// the next call.
func (w *progression) walked(v progressionChange) ([]levelComps, error) {
	if w.holders == nil {
		w.index()
	}
	w.live, w.unread = w.live[:0], w.unread[:0]
	to := min(v.resEnd, len(w.holders))
	if err := w.skip(1 + max(to-v.resStart, 0)); err != nil {
		return nil, err
	}
	for r := v.resStart; r < to; r++ {
		from, _ := slices.BinarySearch(w.holders[r], v.compStart)
		first := len(w.unread)
		layer := v.layerEnd
		for _, c := range w.holders[r][from:] {
			if c >= v.compEnd {
				break
			}
			read := w.comps[c].resolutions[r].layers
			if read >= v.layerEnd {
				if err := w.skip(1); err != nil {
					return nil, err
				}
				continue
			}
			layer = min(layer, read)
			w.unread = append(w.unread, c)
		}
		if comps := w.unread[first:]; len(comps) > 0 {
			w.live = append(w.live, levelComps{r: r, comps: comps, layer: layer})
		}
	}
	return w.live, nil
}

// run walks one progression volume (T.800, B.12.1 bounded as in B.12.2).
func (w *progression) run(v progressionChange) error {
	live, err := w.walked(v)
	if err != nil {
		return err
	}
	switch v.order {
	case orderLRCP:
		first := v.layerEnd
		for _, lv := range live {
			first = min(first, lv.layer)
		}
		for l := first; l < v.layerEnd; l++ {
			for _, lv := range live {
				if err := w.layerLevel(l, lv); err != nil {
					return err
				}
			}
		}
	case orderRLCP:
		for _, lv := range live {
			for l := lv.layer; l < v.layerEnd; l++ {
				if err := w.layerLevel(l, lv); err != nil {
					return err
				}
			}
		}
	case orderRPCL:
		for _, lv := range live {
			var streams []*precinctStream
			for _, c := range lv.comps {
				streams = append(streams, w.stream(c, lv.r, c))
			}
			if err := w.merge(streams, v.layerEnd); err != nil {
				return err
			}
		}
	case orderPCRL:
		// The ranks all differ, so the order the streams are collected in
		// does not show in the walk.
		var streams []*precinctStream
		for _, lv := range live {
			for _, c := range lv.comps {
				streams = append(streams, w.stream(c, lv.r, c*(maxLevels+1)+lv.r))
			}
		}
		return w.merge(streams, v.layerEnd)
	default:
		for {
			// The next component is the lowest still to walk at any level.
			c := v.compEnd
			for _, lv := range live {
				if len(lv.comps) > 0 {
					c = min(c, lv.comps[0])
				}
			}
			if c == v.compEnd {
				break
			}
			var streams []*precinctStream
			for i := range live {
				if lv := &live[i]; len(lv.comps) > 0 && lv.comps[0] == c {
					streams = append(streams, w.stream(c, lv.r, lv.r))
					lv.comps = lv.comps[1:]
				}
			}
			if err := w.merge(streams, v.layerEnd); err != nil {
				return err
			}
		}
	}
	return nil
}

// layerLevel walks the component and precinct loops shared by the two
// layer-major orders, which reach the layers of a component in order.
func (w *progression) layerLevel(l int, lv levelComps) error {
	// A packet's header visits every code-block of its precinct, however
	// short it is, and step looks at the context only every 1024 slots.
	if err := w.ctx.Err(); err != nil {
		return err
	}
	for _, c := range lv.comps {
		res := &w.comps[c].resolutions[lv.r]
		if res.layers > l {
			if err := w.skip(1); err != nil {
				return err
			}
			continue
		}
		for k := range res.precincts {
			if err := w.read(l, lv.r, c, k); err != nil {
				return err
			}
		}
		res.layers = l + 1
	}
	return nil
}

// precinctStream yields the precincts of one resolution level of one
// component in raster order, with the reference grid point at which the
// position loops of T.800, B.12.1.3 to B.12.1.5 reach each: the first grid
// point whose coordinates satisfy their divisibility conditions and at which
// Equation (B-20) names the precinct.
type precinctStream struct {
	c, r int
	res  *resolution
	// k is the next precinct, x and y its grid point.
	k    int
	x, y int
	// rank breaks ties between streams whose next precincts share a grid
	// point, in the order of the loops the progression nests inside the
	// position loops.
	rank int
}

// stream returns the precinct stream of resolution level r of component c,
// which has precincts.
func (w *progression) stream(c, r, rank int) *precinctStream {
	s := &precinctStream{c: c, r: r, res: &w.comps[c].resolutions[r], rank: rank}
	s.locate(w.tx0, w.ty0, w.levels(c)-1-r, w.dx[c], w.dy[c])
	return s
}

// locate sets the grid point of precinct s.k, where shift is NL - r. The
// first precinct of a row or column starts at the tile's edge when the level's
// origin is not a multiple of the precinct size; every other one starts at a
// multiple of XRsiz * 2^(PPx + NL - r) across and YRsiz * 2^(PPy + NL - r)
// down, the divisibility conditions of T.800, B.12.1.3.
func (s *precinctStream) locate(tx0, ty0, shift, dx, dy int) {
	px, py := s.k%s.res.pw, s.k/s.res.pw
	s.x = ((s.res.x0>>s.res.ppx + px) << (s.res.ppx + shift)) * dx
	if px == 0 && s.res.x0%(1<<s.res.ppx) != 0 {
		s.x = tx0
	}
	s.y = ((s.res.y0>>s.res.ppy + py) << (s.res.ppy + shift)) * dy
	if py == 0 && s.res.y0%(1<<s.res.ppy) != 0 {
		s.y = ty0
	}
}

// streamHeap orders precinct streams by the grid point of their next precinct,
// row first, then by rank.
type streamHeap []*precinctStream

func (h streamHeap) Len() int { return len(h) }
func (h streamHeap) Less(i, j int) bool {
	a, b := h[i], h[j]
	if a.y != b.y {
		return a.y < b.y
	}
	if a.x != b.x {
		return a.x < b.x
	}
	return a.rank < b.rank
}
func (h streamHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *streamHeap) Push(x any)   { *h = append(*h, x.(*precinctStream)) }
func (h *streamHeap) Pop() any {
	old := *h
	s := old[len(old)-1]
	*h = old[:len(old)-1]
	return s
}

// merge walks the precincts of streams in the order the position loops reach
// them, reading each precinct's layers below layerEnd not read yet, of which
// there is at least one.
//
// Walking the loops of T.800, B.12.1 literally visits every grid point of the
// tile, which for a tile of 2^32 x 2^32 points never ends. Only the grid
// points that start a precinct matter, and each stream yields them in
// increasing order, so merging the streams visits the same precincts in the
// same order in time proportional to their number.
func (w *progression) merge(streams []*precinctStream, layerEnd int) error {
	h := streamHeap(streams)
	heap.Init(&h)
	for h.Len() > 0 {
		s := h[0]
		for l := s.res.layers; l < layerEnd; l++ {
			if err := w.read(l, s.r, s.c, s.k); err != nil {
				return err
			}
		}
		s.k++
		if s.k == len(s.res.precincts) {
			s.res.layers = layerEnd
			heap.Pop(&h)
			continue
		}
		s.locate(w.tx0, w.ty0, w.levels(s.c)-1-s.r, w.dx[s.c], w.dy[s.c])
		heap.Fix(&h, 0)
	}
	return nil
}
