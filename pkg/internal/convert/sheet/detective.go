package sheet

import (
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Calc draws a trace arrow from a point a quarter of the way across its
// cell and halfway down it: a dot of traceDot points' radius at its start,
// a line traceLine wide, a head traceHead long and twice traceHeadHalf
// wide whose tip is the end cell's point. An arrow from a range starts at
// its first cell, traceRangeLine wide, and a box traceBoxLine wide frames
// the range. A reference to another sheet starts at a square standing on
// its corner, traceIconHalf from its centre to a corner, traceIconAway
// points left of and above the cell's point; a dependent on another sheet
// ends at one traceIconTo points right of and below it. Either moves to
// the other side of the point where it would stand before the sheet's
// first column or row. The arrows are blue, those from a cell that holds
// an error red.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf133688_dont_save_precedents_to_xlsx, Calc's
//     print: dots of 2.835 points' radius 15.99 points into 64.006 point
//     columns, 6.39 below the tops of 12.78 point rows; heads 8.504 long
//     and 5.67 wide; lines 0.1 wide, 1.4173 from the range A1:A2 framed
//     0 wide; Sheet2's arrow from a square centred 28.346 points left of
//     and above C3's point, 6.009 from its centre to a corner, cut by the
//     page at the sheet's top.
//   - probe, ods: a reference to another sheet from A1, C1, B2, A5 and C5
//     sets the square right of A1's and A5's points, below C1's and B2's,
//     left of and above C5's; a dependent on another sheet ends at a
//     square 25.342 points right of and below the cell's point; an arrow
//     from a cell holding #DIV/0! is red, its dot too.
const (
	traceDot       = 2.835
	traceLine      = 0.1
	traceRangeLine = 1.4173
	traceBoxLine   = 0
	traceHead      = 8.504
	traceHeadHalf  = 2.835
	traceIconHalf  = 6.009
	traceIconAway  = 28.346
	traceIconTo    = 25.342
)

// traceArrowCost and traceRefCost are the bytes an arrow and a formula's
// reference hold, and traceCellCost those of a formula cell a trace has
// reached, charged to the conversion's budget.
const (
	traceArrowCost = 256
	traceRefCost   = 48
	traceCellCost  = 64
)

// traceVisitsPerCheck is how many cells and formulas the traces of a sheet
// visit between two checks of the context.
const traceVisitsPerCheck = 4096

// arrowKind is what a trace arrow starts or ends at.
type arrowKind uint8

// The arrow kinds.
const (
	// cellArrow runs from one cell to another.
	cellArrow arrowKind = iota
	// rangeArrow runs from a framed range to a cell.
	rangeArrow
	// fromOther runs from the square of another sheet to a cell.
	fromOther
	// toOther runs from a cell to the square of another sheet.
	toOther
)

// traceArrow is one arrow a sheet's traces draw.
type traceArrow struct {
	kind arrowKind
	// from is the cell or the range the arrow starts at, to the cell it
	// ends at; toOther starts at from's first cell.
	from Range
	to   [2]int
	// err marks an arrow from a cell that holds an error, drawn red.
	err bool
}

// traceRef is a reference a formula holds: a range of the sheet whose
// index is sheet; other marks a sheet that is not the formula's own.
type traceRef struct {
	rg    Range
	sheet int
	other bool
}

// traceIndex holds what the traces of a book need across its sheets: the
// arrows of each sheet once replayed, and the references of every
// formula once a dependents trace needs them.
type traceIndex struct {
	arrows   map[*Sheet][]traceArrow
	formulas []tracedFormula
	indexed  bool
}

// tracedFormula is a formula cell of the book and the references it holds.
type tracedFormula struct {
	sheet, row, col int
	refs            []traceRef
}

// traceState replays one sheet's traces.
type traceState struct {
	b      *builder
	g      *grid
	s      int
	visits int
	arrows []traceArrow
	seen   map[traceArrow]bool
	// failed holds the cells of an error an arrow of errors starts from.
	failed map[[2]int]bool
}

// traceArrows returns the arrows the traces of the sheet g shows draw, as
// Calc replays them when it loads the book: each trace of precedents adds
// one level of the arrows from the cells the formulas read, each trace of
// dependents one level of the arrows to the formulas that read them, a
// removal takes the last level away, and a trace of errors draws the
// arrows from the cells the error comes from, to the cells whose own
// formulas make it. A formula's references are the addresses between its
// brackets (ODF 1.3 Part 4, 5.8); a reference to another sheet draws an
// arrow from or to that sheet's square and is not followed.
//
// # Corpus evidence
//
//   - probe, ods: a cell's table:highlighted-range draws nothing alone;
//     trace-precedents applied once draws the cells its formula reads,
//     twice also theirs, thrice once more; two then remove-precedents
//     draws one level; trace-dependents alike; trace-errors on a cell
//     whose error comes from B1 and A1 draws A1 to B1 and B1 to the cell,
//     red, and no arrow from a precedent without an error.
//   - libreoffice/ods: sc/tdf133688_dont_save_precedents_to_xlsx, two
//     trace-precedents on C4 and one on Sheet2's C3.
func (b *builder) traceArrows(g *grid) []traceArrow {
	sh := g.sh
	if len(sh.Traces) == 0 {
		return nil
	}
	if b.traces == nil {
		b.traces = &traceIndex{arrows: map[*Sheet][]traceArrow{}}
	}
	if a, ok := b.traces.arrows[sh]; ok {
		return a
	}
	s := -1
	for i, o := range b.doc.Sheets {
		if o != nil && o.Name == sh.Name {
			s = i
			break
		}
	}
	// The levels each traced cell shows, in the order the cells were
	// first traced.
	type levels struct {
		cell       [2]int
		prec, deps int
		errs       bool
	}
	var order []*levels
	byCell := map[[2]int]*levels{}
	for _, t := range sh.Traces {
		k := [2]int{t.Row, t.Column}
		l := byCell[k]
		if l == nil {
			l = &levels{cell: k}
			byCell[k] = l
			order = append(order, l)
		}
		switch t.Kind {
		case TracePrecedents:
			l.prec++
		case TraceDependents:
			l.deps++
		case RemovePrecedents:
			l.prec = max(l.prec-1, 0)
		case RemoveDependents:
			l.deps = max(l.deps-1, 0)
		case TraceErrors:
			l.errs = true
		}
	}
	ts := &traceState{b: b, g: g, s: s, seen: map[traceArrow]bool{}, failed: map[[2]int]bool{}}
	for _, l := range order {
		ts.precedents(l.cell, l.prec)
		ts.dependents(l.cell, l.deps)
		if l.errs {
			ts.errors(l.cell)
		}
	}
	b.traces.arrows[sh] = ts.arrows
	return ts.arrows
}

// add records an arrow once, false when the budget does not hold it.
func (ts *traceState) add(a traceArrow) bool {
	if ts.seen[a] {
		return true
	}
	if !limits.BudgetFrom(ts.b.ctx).Take(1, traceArrowCost, traceName) {
		return false
	}
	ts.seen[a] = true
	ts.arrows = append(ts.arrows, a)
	return true
}

// visit counts a visited cell, false once the conversion stops.
func (ts *traceState) visit() bool {
	ts.visits++
	return ts.visits%traceVisitsPerCheck != 0 || ts.b.ctx.Err() == nil
}

// reach records the formula cell k as reached by a trace, false when the
// budget does not hold it.
func (ts *traceState) reach(done map[[2]int]bool, k [2]int) bool {
	done[k] = true
	return limits.BudgetFrom(ts.b.ctx).Take(1, traceCellCost, traceName)
}

// traceName is what a refusal calls what the traces of a sheet hold.
const traceName = "trace arrows"

// precedents draws n levels of the arrows into cell from the cells its
// formula reads.
func (ts *traceState) precedents(cell [2]int, n int) {
	frontier := [][2]int{cell}
	done := map[[2]int]bool{cell: true}
	for range n {
		var next [][2]int
		for _, at := range frontier {
			for _, ref := range ts.refsOf(at) {
				a := traceArrow{kind: rangeArrow, from: ref.rg, to: at}
				switch {
				case ref.other:
					a = traceArrow{kind: fromOther, to: at}
				case ref.rg.FirstRow == ref.rg.LastRow && ref.rg.FirstColumn == ref.rg.LastColumn:
					a.kind = cellArrow
					a.err = ts.isError(ref.rg.FirstRow, ref.rg.FirstColumn)
				}
				if !ts.add(a) {
					return
				}
				if ref.other {
					continue
				}
				for k, c := range ts.g.stored(ref.rg) {
					if !ts.visit() {
						return
					}
					if done[k] || c.Formula == "" {
						continue
					}
					if !ts.reach(done, k) {
						return
					}
					next = append(next, k)
				}
			}
		}
		if frontier = next; len(frontier) == 0 {
			return
		}
	}
}

// dependents draws n levels of the arrows from cell to the formulas that
// read it.
func (ts *traceState) dependents(cell [2]int, n int) {
	if n == 0 {
		return
	}
	formulas := ts.b.tracedFormulas()
	frontier := [][2]int{cell}
	done := map[[2]int]bool{cell: true}
	for range n {
		var next [][2]int
		for _, at := range frontier {
			for i := range formulas {
				f := &formulas[i]
				if !ts.visit() {
					return
				}
				for _, ref := range f.refs {
					// A formula reads the cell through a reference to its
					// sheet, from that sheet or from another.
					if ref.sheet != ts.s || !inRange(ref.rg, at) {
						continue
					}
					if f.sheet != ts.s {
						if !ts.add(traceArrow{kind: toOther, from: Range{FirstRow: at[0], FirstColumn: at[1], LastRow: at[0], LastColumn: at[1]}}) {
							return
						}
						break
					}
					a := traceArrow{kind: rangeArrow, from: ref.rg, to: [2]int{f.row, f.col}}
					if ref.rg.FirstRow == ref.rg.LastRow && ref.rg.FirstColumn == ref.rg.LastColumn {
						a.kind = cellArrow
						a.err = ts.isError(at[0], at[1])
					}
					if !ts.add(a) {
						return
					}
					if k := [2]int{f.row, f.col}; !done[k] {
						if !ts.reach(done, k) {
							return
						}
						next = append(next, k)
					}
				}
			}
		}
		if frontier = next; len(frontier) == 0 {
			return
		}
	}
}

// errors draws the arrows into cell from the cells of its sheet that
// hold an error, then into those from theirs, as far as the errors go.
func (ts *traceState) errors(cell [2]int) {
	waiting := [][2]int{cell}
	for len(waiting) > 0 {
		last := len(waiting) - 1
		at := waiting[last]
		if waiting = waiting[:last]; !ts.errorsInto(at, &waiting) {
			return
		}
	}
}

// errorsInto draws the arrows into cell from the cells it reads that hold an
// error and adds those met for the first time to waiting, the first one last;
// false once the conversion stops.
func (ts *traceState) errorsInto(cell [2]int, waiting *[][2]int) bool {
	from := len(*waiting)
	for _, ref := range ts.refsOf(cell) {
		if ref.other {
			continue
		}
		for k, c := range ts.g.stored(ref.rg) {
			if !ts.visit() {
				return false
			}
			if c.Value.Kind != Error {
				continue
			}
			a := traceArrow{kind: cellArrow, from: Range{FirstRow: k[0], FirstColumn: k[1], LastRow: k[0], LastColumn: k[1]}, to: cell, err: true}
			if ref.rg.FirstRow != ref.rg.LastRow || ref.rg.FirstColumn != ref.rg.LastColumn {
				a = traceArrow{kind: rangeArrow, from: ref.rg, to: cell, err: true}
			}
			known := ts.seen[a]
			if !ts.add(a) {
				return false
			}
			if !known || a.kind == rangeArrow && !ts.failed[k] {
				*waiting = append(*waiting, k)
			}
			ts.failed[k] = true
		}
	}
	slices.Reverse((*waiting)[from:])
	return true
}

// formula returns the formula of the cell at (r, c), "" for none.
func (ts *traceState) formula(r, c int) string {
	if cell := ts.g.cell(r, c); cell != nil {
		return cell.Formula
	}
	return ""
}

// isError reports a cell of the sheet that holds an error.
func (ts *traceState) isError(r, c int) bool {
	cell := ts.g.cell(r, c)
	return cell != nil && cell.Value.Kind == Error
}

// refsOf returns the references of the formula of the cell at.
func (ts *traceState) refsOf(at [2]int) []traceRef {
	f := ts.formula(at[0], at[1])
	if f == "" {
		return nil
	}
	return ts.b.formulaRefs(f, ts.s)
}

// inRange reports the cell at inside rg.
func inRange(rg Range, at [2]int) bool {
	return at[0] >= rg.FirstRow && at[0] <= rg.LastRow && at[1] >= rg.FirstColumn && at[1] <= rg.LastColumn
}

// tracedFormulas returns the formulas of the book with their references,
// read once.
func (b *builder) tracedFormulas() []tracedFormula {
	if b.traces.indexed {
		return b.traces.formulas
	}
	b.traces.indexed = true
	for s, sh := range b.doc.Sheets {
		if sh == nil {
			continue
		}
		for i, row := range sh.Rows {
			if i%rowsPerCheck == 0 && b.ctx.Err() != nil {
				return b.traces.formulas // the caller's context ends the conversion
			}
			for _, c := range row.Cells {
				if c.Formula == "" {
					continue
				}
				refs := b.formulaRefs(c.Formula, s)
				if !limits.BudgetFrom(b.ctx).Take(int64(len(refs)+1), traceRefCost, "trace references") {
					return b.traces.formulas
				}
				b.traces.formulas = append(b.traces.formulas, tracedFormula{sheet: s, row: row.Index, col: c.Column, refs: refs})
			}
		}
	}
	return b.traces.formulas
}

// formulaRefs returns the references of the formula f of a cell of sheet
// s: the addresses between its brackets outside its strings (ODF 1.3 Part
// 4, 5.8 and 5.4); a reference to another
// document, or to a sheet the book does not hold, is left out.
func (b *builder) formulaRefs(f string, s int) []traceRef {
	var out []traceRef
	sheetIndex := func(name string) int {
		for i, sh := range b.doc.Sheets {
			if sh != nil && strings.EqualFold(sh.Name, name) {
				return i
			}
		}
		return -1
	}
	for i := 0; i < len(f); i++ {
		switch f[i] {
		case '"':
			// A string ends at a lone quotation mark; two stand for one.
			for i++; i < len(f); i++ {
				if f[i] == '"' {
					if i+1 < len(f) && f[i+1] == '"' {
						i++
						continue
					}
					break
				}
			}
		case '[':
			end := strings.IndexByte(f[i:], ']')
			if end < 0 {
				return out
			}
			s0, r0, c0, r1, c1, ok := odfAddress(f[i+1:i+end], s, 0, 0, sheetIndex)
			i += end
			if !ok || s0 < 0 || r0 < 0 || c0 < 0 || r1 < 0 || c1 < 0 {
				continue
			}
			out = append(out, traceRef{rg: Range{FirstRow: min(r0, r1), FirstColumn: min(c0, c1), LastRow: max(r0, r1), LastColumn: max(c0, c1)}, sheet: s0, other: s0 != s})
		}
	}
	return out
}

// traceFrags returns the arrows of the page's sheet over the cells of its
// regions, each region's clipped to it: the frame of a range, the line,
// the dot and the head, as Calc draws them.
func (b *pageBuilder) traceFrags(regs []*region) []typeset.Fragment {
	arrows := b.traceArrows(b.g)
	if len(arrows) == 0 {
		return nil
	}
	g := b.g
	var out []typeset.Fragment
	for _, rg := range regs {
		var content []typeset.Fragment
		point := func(r, c int) (float64, float64, bool) {
			w, h := g.colWidth(c), g.rowHeight(r)
			if w <= 0 || h <= 0 {
				return 0, 0, false
			}
			x := rg.x(g, c) + float64(w/4)
			if rg.rtl {
				x = rg.x(g, c) + float64(w*3/4)
			}
			return x, rg.y(g, r) + float64(h/2), true
		}
		// shows reports a box from (x1, y1) to (x2, y2), or the reverse, that
		// a line along its edges or across it draws in the region.
		shows := func(x1, y1, x2, y2 float64) bool {
			const pad = traceHead + traceDot + traceRangeLine
			return min(x1, x2)-pad <= rg.x0+rg.w && max(x1, x2)+pad >= rg.x0 && min(y1, y2)-pad <= rg.y0+rg.h && max(y1, y2)+pad >= rg.y0
		}
		for _, a := range arrows {
			color := typeset.Color{B: 1, A: 1}
			if a.err {
				color = typeset.Color{R: 1, A: 1}
			}
			fill := &typeset.Fill{Color: color}
			fx, fy, ok := point(a.from.FirstRow, a.from.FirstColumn)
			tx, ty, ok2 := point(a.to[0], a.to[1])
			width := traceLine
			switch a.kind {
			case fromOther:
				if !ok2 {
					continue
				}
				fx, fy = tx-traceIconAway, ty-traceIconAway
				if fx < rg.x(g, 0) {
					fx = tx + traceIconAway
				}
				if fy < rg.y(g, 0) {
					fy = ty + traceIconAway
				}
				content = append(content, &typeset.Path{Ops: diamondOps(fx, fy, traceIconHalf), Fill: fill})
			case toOther:
				if !ok {
					continue
				}
				tx, ty = fx+traceIconTo, fy+traceIconTo
				content = append(content,
					&typeset.Path{Ops: typeset.LineOps(fx, fy, tx, ty), Stroke: &typeset.Stroke{Color: color, Width: width}},
					&typeset.Path{Ops: typeset.EllipseOps(fx, fy, traceDot, traceDot), Fill: fill},
					&typeset.Path{Ops: diamondOps(tx, ty, traceIconHalf), Fill: fill})
				continue
			case rangeArrow:
				if !ok || !ok2 {
					continue
				}
				width = traceRangeLine
				x1, y1 := rg.x(g, a.from.FirstColumn), rg.y(g, a.from.FirstRow)
				x2, y2 := rg.x(g, a.from.LastColumn+1), rg.y(g, a.from.LastRow+1)
				if !shows(min(x1, x2, fx, tx), min(y1, fy, ty), max(x1, x2, fx, tx), max(y2, fy, ty)) {
					continue
				}
				content = append(content, &typeset.Path{Ops: typeset.RectOps(typeset.Rect{X: min(x1, x2), Y: y1, Width: max(x1, x2) - min(x1, x2), Height: y2 - y1}), Stroke: &typeset.Stroke{Color: color, Width: traceBoxLine}})
			case cellArrow:
				if !ok || !ok2 || !shows(fx, fy, tx, ty) {
					continue
				}
			}
			content = append(content, arrowFrags(fx, fy, tx, ty, width, color, a.kind != fromOther)...)
		}
		if len(content) == 0 {
			continue
		}
		out = append(out, &typeset.Group{
			Transform: typeset.Identity,
			Clip:      &typeset.Path{Ops: typeset.RectOps(typeset.Rect{X: rg.x0, Y: rg.y0, Width: rg.w, Height: rg.h}), Fill: &typeset.Fill{}},
			Opacity:   1,
			Content:   content,
		})
	}
	return out
}

// arrowFrags returns the line from (fx, fy) to the base of the head whose
// tip is (tx, ty), the head, and with dot the dot at the start.
func arrowFrags(fx, fy, tx, ty, width float64, color typeset.Color, dot bool) []typeset.Fragment {
	dx, dy := tx-fx, ty-fy
	d := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	if d <= 0 {
		return nil
	}
	ux, uy := dx/d, dy/d
	bx, by := tx-float64(ux*traceHead), ty-float64(uy*traceHead)
	fill := &typeset.Fill{Color: color}
	out := []typeset.Fragment{&typeset.Path{Ops: typeset.LineOps(fx, fy, bx, by), Stroke: &typeset.Stroke{Color: color, Width: width}}}
	if dot {
		out = append(out, &typeset.Path{Ops: typeset.EllipseOps(fx, fy, traceDot, traceDot), Fill: fill})
	}
	px, py := float64(-uy*traceHeadHalf), float64(ux*traceHeadHalf)
	out = append(out, &typeset.Path{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: tx, Y: ty}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: bx + px, Y: by + py}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: bx - px, Y: by - py}}},
		{Kind: typeset.ClosePath},
	}, Fill: fill})
	return out
}

// diamondOps returns the path of a square standing on its corner, centred
// on (cx, cy), half from its centre to a corner.
func diamondOps(cx, cy, half float64) []typeset.PathOp {
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: cx + half, Y: cy}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: cx, Y: cy + half}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: cx - half, Y: cy}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: cx, Y: cy - half}}},
		{Kind: typeset.ClosePath},
	}
}
