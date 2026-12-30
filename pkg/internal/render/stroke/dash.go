package stroke

import (
	"fmt"
	"math"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// dashPattern is a validated dash array (ISO 32000-1, 8.4.3.6) with an even
// number of elements, the first of each pair "on".
type dashPattern struct {
	lengths []float64
	phase   float64
}

// newDashPattern validates a dash array and phase and reports false when the
// stroke is solid. Per 8.4.3.6 an empty array is solid, and an odd-length
// array repeats, so its elements alternate between on and off from one
// repetition to the next.
//
// 8.4.3.6 requires elements that are nonnegative and not all zero. An array
// that breaks this strokes solid: an all-zero array has no off part to
// leave, and pdf.js, whose canvas setLineDash ignores an array holding a
// negative or non-finite length, draws such a stroke solid. A non-finite
// phase counts as zero.
func newDashPattern(arr []float64, phase float64) (dashPattern, bool) {
	if len(arr) == 0 {
		return dashPattern{}, false
	}
	total := 0.0
	for _, v := range arr {
		if !finite(v) || v < 0 {
			return dashPattern{}, false
		}
		total += v
	}
	if total == 0 || !finite(total) {
		return dashPattern{}, false
	}
	lengths := append([]float64(nil), arr...)
	if len(lengths)%2 == 1 {
		lengths = append(lengths, arr...)
		if total *= 2; !finite(total) {
			return dashPattern{}, false
		}
	}
	if !finite(phase) {
		phase = 0
	}
	phase = math.Mod(phase, total)
	if phase < 0 {
		phase += total
	}
	return dashPattern{lengths: lengths, phase: phase}, true
}

// start returns the element the pattern is in at its phase and the length
// left in it. A phase on the boundary between two elements starts the later
// one, except a zero phase, which starts the first element even when it has
// zero length, so a pattern beginning with a zero-length dash paints a dot at
// the start.
func (dp dashPattern) start() (idx int, rem float64) {
	ph := dp.phase
	// The phase is at most the total, so the walk ends within one pass; the
	// bound only documents that.
	for range 2 * len(dp.lengths) {
		if ph <= 0 || ph < dp.lengths[idx] {
			break
		}
		ph -= dp.lengths[idx]
		idx = (idx + 1) % len(dp.lengths)
	}
	return idx, dp.lengths[idx] - max(ph, 0)
}

// apply cuts each piece into its dashes. Each piece restarts the pattern: the
// pieces are subpaths, and 8.4.3.6 applies the phase at the start of each.
// A dash spanning the start of a closed subpath stays two capped dashes. The
// dashes may have most ends in all.
func (dp dashPattern) apply(in []piece, most int) ([]piece, error) {
	var out []piece
	toggles := 0
	for _, pc := range in {
		if len(pc.pts) == 1 {
			// A degenerate subpath has no length to lay the pattern along:
			// it paints (with round caps, 8.5.3.2) when the pattern starts
			// on.
			if idx, _ := dp.start(); idx%2 == 0 {
				out = append(out, pc)
			}
			continue
		}
		var err error
		out, err = dp.cut(pc, out, &toggles, most)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (dp dashPattern) cut(pc piece, out []piece, toggles *int, most int) ([]piece, error) {
	c := dashPieces{out: out}
	d := dasher{dp: dp, to: &c, toggles: *toggles}
	d.start(pc.pts[0])
	segs := len(pc.pts) - 1
	if pc.closed {
		segs++
	}
	for i := range segs {
		a, b := pc.pts[i], pc.pts[(i+1)%len(pc.pts)]
		l := detmath.Hypot(b.X-a.X, b.Y-a.Y)
		if !d.segment(a, b, l, 0, l, pc.smooth[(i+1)%len(pc.pts)], most) {
			return nil, fmt.Errorf("more than %d dashes: %w", most/2, ErrTooComplex)
		}
	}
	d.end()
	*toggles = d.toggles
	return c.out, nil
}

// dashes takes the dashes of a line, each a polyline.
type dashes interface {
	begin(at geom.Point, capped bool)
	add(p geom.Point, smooth bool)
	// end ends the dash, which runs along the unit vector along at its end. zero
	// says its element of the pattern has zero length.
	end(along geom.Point, zero, capped bool)
}

// dashPieces keeps each dash as a piece.
type dashPieces struct {
	out []piece
	cur piece
}

func (c *dashPieces) begin(at geom.Point, _ bool) {
	c.cur = piece{}
	c.cur.add(at, false)
}

func (c *dashPieces) add(p geom.Point, smooth bool) { c.cur.add(p, smooth) }

func (c *dashPieces) end(along geom.Point, zero, _ bool) {
	c.cur.tangent = along
	dash := c.cur.dedupe()
	// A single point is a dash only when its element has zero length, and then
	// paints its two caps alone (8.4.3.6 caps both ends of every dash);
	// otherwise it is a dash that begins where the subpath ends, and paints
	// nothing.
	if len(dash.pts) > 1 || zero {
		c.out = append(c.out, dash)
	}
}

// dasher lays a pattern along the segments of a subpath, one after another.
type dasher struct {
	dp dashPattern
	to dashes
	// idx is the element the pattern is in, on when it paints and zero when it
	// also has no length, and rem the length left in it.
	idx      int
	rem      float64
	on, zero bool
	along    geom.Point // the unit vector along the last segment
	toggles  int        // how often the pattern passed from one element to the next
}

// start begins a subpath at p.
func (d *dasher) start(p geom.Point) {
	idx, rem := d.dp.start()
	d.enter(idx, rem)
	if d.on {
		d.to.begin(p, true)
	}
}

func (d *dasher) enter(idx int, rem float64) {
	d.idx, d.rem, d.on = idx, rem, idx%2 == 0
	d.zero = d.on && d.dp.lengths[idx] == 0
}

// segment goes on along the segment from a to b, of length l, from the length t
// of it the pattern has reached to the length t1. smooth says a curve goes on
// through b. It reports false when the pattern toggled more than limit times.
func (d *dasher) segment(a, b geom.Point, l, t, t1 float64, smooth bool, limit int) bool {
	d.along = geom.Point{X: (b.X - a.X) / l, Y: (b.Y - a.Y) / l}
	for d.rem <= t1-t {
		if d.toggles++; d.toggles > limit {
			return false
		}
		t += d.rem
		p := pointAt(a, b, d.along, l, t)
		if d.on {
			d.to.add(p, false)
			d.to.end(d.along, d.zero, true)
		} else {
			d.to.begin(p, true)
		}
		idx := (d.idx + 1) % len(d.dp.lengths)
		d.enter(idx, d.dp.lengths[idx])
	}
	d.rem -= t1 - t
	if d.on {
		d.to.add(pointAt(a, b, d.along, l, t1), smooth && t1 >= l)
	}
	return true
}

// end ends the subpath.
func (d *dasher) end() {
	if d.on {
		d.to.end(d.along, d.zero, true)
	}
}

// pointAt returns the point at length t of the segment from a to b, of length l
// and unit direction d.
func pointAt(a, b, d geom.Point, l, t float64) geom.Point {
	if t >= l {
		return b
	}
	return geom.Point{X: a.X + float64(d.X*t), Y: a.Y + float64(d.Y*t)}
}

// dashIndex finds where a pattern is at any length along a line, in time
// logarithmic in its elements.
type dashIndex struct {
	dashPattern
	// ends holds the length of the pattern up to the end of each element, and
	// inked how much of that length paints once the caps have filled their share
	// of the gaps.
	ends, inked []float64
	fill        float64 // the length of a gap the caps at its ends fill
}

// newDashIndex indexes dp, whose caps fill the length fill of each gap.
func newDashIndex(dp dashPattern, fill float64) dashIndex {
	x := dashIndex{dashPattern: dp, fill: fill}
	var end, inked float64
	for i, l := range dp.lengths {
		end += l
		if i%2 == 0 {
			inked += l
		} else {
			inked += min(l, fill)
		}
		x.ends, x.inked = append(x.ends, end), append(x.inked, inked)
	}
	return x
}

// at returns the element the pattern is in at length u from its start, and the
// length left in it.
func (x *dashIndex) at(u float64) (idx int, rem float64) {
	_, in := x.turns(u)
	return x.within(in)
}

// within returns the element at length in from the start of the pattern, at most
// its whole length, and the length left in it.
func (x *dashIndex) within(in float64) (idx int, rem float64) {
	idx = min(sort.Search(len(x.ends), func(i int) bool { return x.ends[i] > in }), len(x.ends)-1)
	return idx, max(x.ends[idx]-in, 0)
}

// turns returns how often the pattern was laid whole at length u, and the length
// of it laid since.
func (x *dashIndex) turns(u float64) (n, in float64) {
	total := x.ends[len(x.ends)-1]
	in = math.Mod(u, total)
	return math.Round((u - in) / total), in
}

// lost reports whether the pattern is too short to be laid at length u of a
// line: a float64 near u may be off by more than an element, and by the whole
// pattern in one turn of it, so its dashes have no place, and laying them one
// after the other may get nowhere.
func (x *dashIndex) lost(u float64) bool {
	spacing := math.Nextafter(u, math.Inf(1)) - u
	return float64(spacing*float64(len(x.ends))) > x.ends[len(x.ends)-1]
}

// passed returns how many elements the pattern has passed at length u.
func (x *dashIndex) passed(u float64) float64 {
	n, in := x.turns(u)
	idx, _ := x.within(in)
	return float64(n*float64(len(x.ends))) + float64(idx)
}

// ink returns how much of the length u paints. It serves a pixel at a time of a
// line, and finds the turns by a division, cheaper than [math.Mod] and off by
// no more than the rounding of u.
func (x *dashIndex) ink(u float64) float64 {
	total := x.ends[len(x.ends)-1]
	n := math.Floor(u / total)
	idx, rem := x.within(min(max(u-float64(n*total), 0), total))
	in, before := x.lengths[idx]-rem, 0.0
	if idx > 0 {
		before = x.inked[idx-1]
	}
	if idx%2 == 1 {
		in = min(in, x.fill)
	}
	return float64(n*x.inked[len(x.inked)-1]) + before + in
}
