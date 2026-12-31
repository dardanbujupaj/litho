package layout

import "math"

// This file finds which glyph runs of a line one decoration line spans. A
// run carries a decoration of each box around it that has one, and each asks
// the same of the runs beside it: what they sit in is read once a line, not
// once a decoration.

// lineRuns is what the decorations of line l ask of its glyph runs.
type lineRuns struct {
	l *lineBox
	// places holds where each item of the line sits, by index.
	places []runPlace
	// boxBase and nodeBase hold the baseline of each inline box on the
	// line, by box and by node, once a decoration asks for one of many
	// ([painter.decoBaseline]).
	boxBase  map[*box]float64
	nodeBase map[*Node]float64
	// starts holds the left edge of the first glyph run each decorating
	// box decorates ([painter.decoStart]), once a decoration asks for it.
	starts map[*box]float64
}

// runPlace is what the inline boxes around a glyph run give it: the offsets
// of the relatively positioned ones, the innermost one of a group effect and
// whether its line is turned over. known reports one found.
type runPlace struct {
	ox, oy        float64
	owner         *box
	turned, known bool
}

// runsOf returns what the decorations of line l ask of its glyph runs.
func (p *painter) runsOf(l *lineBox) *lineRuns {
	lr := &p.runs
	if lr.l != l {
		places := lr.places[:0]
		for range l.items {
			places = append(places, runPlace{})
		}
		*lr = lineRuns{l: l, places: places}
	}
	return lr
}

// place returns where item i of the line sits.
func (p *painter) place(lr *lineRuns, i int) *runPlace {
	w := &lr.places[i]
	if !w.known {
		b := lr.l.items[i].box
		w.ox, w.oy = inlineOffset(b.parent)
		w.owner, w.turned, w.known = effectOwner(b, parentBox), transposed(p.e.frameOf(b)), true
	}
	return w
}

// decoRun returns the first and last indices in the line's items of the runs
// that draw decoration line k of decoration i of item at, drawn as g says,
// with it: it and the runs beside it that the decoration decorates at the
// same place, in the same colour and moved by the same relative offset. It
// reports false when another run of them draws the line: the first for an
// underline or overline, the last for a line-through (last). at is -1 for an
// item that is not one of the line's.
func (p *painter) decoRun(lr *lineRuns, at, i, k int, g decoGeom, last bool) (int, int, bool) {
	if at < 0 {
		return 0, -1, false
	}
	items := lr.l.items
	d := items[at].box.decos[i]
	joins := func(m, n int) bool {
		a, b := items[m], items[n]
		if b.text == nil || b.text.Face == nil || b.box == nil || b.box.hidden {
			return false
		}
		if math.Abs(a.x+a.w-b.x) > metricSlack && math.Abs(b.x+b.w-a.x) > metricSlack {
			return false
		}
		if !hasDeco(b.box.decos, d, i) {
			return false
		}
		in, bn := p.place(lr, at), p.place(lr, n)
		if bn.ox != in.ox || bn.oy != in.oy || bn.owner != in.owner {
			return false
		}
		bg, ok := p.decoGeom(b, lr.l, d, nil, bn.turned)
		return ok && bg.color == g.color && bg.thick == g.thick && bg.y[k] == g.y[k]
	}
	cut := func(i int) bool { return i < len(p.cuts) && p.cuts[i] }
	from, to := at, at
	for from > 0 && !cut(from) && joins(from, from-1) {
		if !last {
			return 0, -1, false
		}
		from--
	}
	for to+1 < len(items) && !cut(to+1) && joins(to, to+1) {
		if last {
			return 0, -1, false
		}
		to++
	}
	return from, to, true
}

// hasDeco reports whether d is one of ds. It looks at index i first, where
// the runs inside the box that made d all have it: each box adds its
// decoration after those of the boxes around it.
func hasDeco(ds []deco, d deco, i int) bool {
	if i < len(ds) && ds[i] == d {
		return true
	}
	for _, o := range ds {
		if o == d {
			return true
		}
	}
	return false
}

// fewFrags is how many inline box fragments of a line [painter.decoBaseline]
// looks through for a box before it indexes them.
const fewFrags = 8

// decoBaseline returns the baseline, below the line top, of the decorating
// box of d on line l: the line's for a block container, the inline box's
// own for an inline box, the baseline of item it when the box is not on
// the line.
func (p *painter) decoBaseline(it *lineItem, l *lineBox, d deco) float64 {
	o := d.origin
	if o == nil {
		return it.baseline
	}
	if o.kind != kindInline {
		return l.baseline
	}
	if len(l.frags) <= fewFrags {
		for _, f := range l.frags {
			if f.box == o || o.node != nil && f.box.node == o.node {
				return f.base
			}
		}
		return it.baseline
	}
	lr := p.runsOf(l)
	if lr.boxBase == nil {
		lr.boxBase, lr.nodeBase = make(map[*box]float64, len(l.frags)), make(map[*Node]float64, len(l.frags))
		for _, f := range l.frags {
			if _, ok := lr.boxBase[f.box]; !ok {
				lr.boxBase[f.box] = f.base
			}
			if n := f.box.node; n != nil {
				if _, ok := lr.nodeBase[n]; !ok {
					lr.nodeBase[n] = f.base
				}
			}
		}
	}
	base, ok := lr.boxBase[o]
	if o.node != nil {
		base, ok = lr.nodeBase[o.node]
	}
	if !ok {
		return it.baseline
	}
	return base
}

// decoStart returns the left edge, relative to the line box, of the first
// glyph run of the line that d decorates, item it among them: a wavy line
// keeps its phase from there across the runs of other boxes.
func (p *painter) decoStart(it *lineItem, lr *lineRuns, d deco) float64 {
	if d.origin == nil || !p.blink() {
		return it.x
	}
	if lr.starts == nil {
		lr.starts = map[*box]float64{}
		for _, o := range lr.l.items {
			if o.text == nil {
				continue
			}
			for _, od := range o.box.decos {
				if x, ok := lr.starts[od.origin]; !ok || o.x < x {
					lr.starts[od.origin] = o.x
				}
			}
		}
	}
	if x, ok := lr.starts[d.origin]; ok {
		return min(x, it.x)
	}
	return it.x
}
