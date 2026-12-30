package layout

import (
	"log/slog"
	"math"

	gofont "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// textClip returns the clip of background-clip: text for the box b (CSS
// Backgrounds 4, 2.4): the outlines of the glyphs b and its in-flow
// descendants draw, inline blocks and relatively positioned boxes
// included, in the painter's coordinates; nil when b draws none. r is the
// border box the background paints on: an inline box, which paints it on
// each of its fragments, clips each to the lines whose glyphs reach it.
func (p *painter) textClip(b *box, r typeset.Rect) *typeset.Path {
	var ops []typeset.PathOp
	addRun := func(t *typeset.Text, x, y float64) {
		if t == nil || t.Face == nil || p.e.err != nil {
			return
		}
		f := p.outlineFace(t.Face)
		if f == nil {
			return
		}
		upem := float64(f.Upem())
		if upem == 0 {
			return
		}
		k := t.Size / upem
		for i, g := range t.Glyphs {
			hs := hscale(t)
			ox, oy := x+float64(g.X*hs), y+t.GlyphY(i)
			ops = appendGlyph(ops, f, g.GID, ox, oy, k, hs, t.Skew)
		}
		// Twice, for the copy of a slice that grows.
		p.e.checkRoom(2*typeset.PathOpsCost(len(ops)), "the clip of a background to its text")
	}
	// holder is the block container whose lines hold the inline box b, which
	// clips to its own text; nil for any other box.
	var holder *box
	if b.kind == kindInline {
		for holder = b.parent; holder != nil && holder.kind == kindInline; {
			holder = holder.parent
		}
		if holder == nil {
			return nil
		}
	}
	// As deep as the box tree, which [maxTreeDepth] bounds.
	var walk func(c *box, dx, dy float64)
	walk = func(c *box, dx, dy float64) {
		if c.hidden && c.kind != kindBlock {
			return
		}
		for i, l := range c.lines {
			var fl *firstLine
			if c == holder {
				if i == 0 {
					fl = p.e.firstLines[c]
				}
				if ink := p.lineInk(l); l.y+dy+ink[1] <= r.Y || l.y+dy+ink[0] >= r.Y+r.Height {
					continue
				}
			}
			for _, it := range l.items {
				if it.box == nil || c == holder && !descends(fl.parentOf(it.box), b) {
					continue
				}
				ox, oy := inlineOffset(it.box.parent)
				if it.atomic != nil {
					ax, ay := offset(it.atomic)
					walk(it.atomic, dx+ox+ax, dy+oy+ay)
					continue
				}
				if it.text == nil || it.box.hidden {
					continue
				}
				addRun(it.text, l.x+it.text.Origin.X+dx+ox, l.y+it.text.Origin.Y+dy+oy)
				// The background clips to the emphasis marks too, as
				// Chromium clips it: they are glyphs of the text's
				// geometry (CSS Backgrounds 4, 2.4).
				for _, m := range p.e.markRuns(it) {
					addRun(&m, l.x+m.Origin.X+dx+ox, l.y+m.Origin.Y+dy+oy)
				}
			}
		}
		if c == holder {
			return
		}
		for _, k := range c.kids {
			if k.abs || k.inline || k.kind == kindInline || k.kind == kindText || k.kind == kindBreak {
				continue
			}
			kx, ky := offset(k)
			walk(k, dx+kx, dy+ky)
		}
	}
	if holder != nil {
		walk(holder, p.dx, p.dy)
	} else {
		walk(b, p.dx, p.dy)
	}
	if len(ops) == 0 {
		return nil
	}
	return &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: typeset.NonZero}}
}

// lineInk returns the highest and the lowest point, from the top of the
// line l, that the outlines of its text and emphasis marks reach, their
// relative offsets included: everywhere for a line that holds an atomic
// inline. Each line is read once.
func (p *painter) lineInk(l *lineBox) [2]float64 {
	if ink, ok := p.inks[l]; ok {
		return ink
	}
	ink := [2]float64{math.Inf(1), math.Inf(-1)}
	add := func(t *typeset.Text, y float64) {
		if t == nil || t.Face == nil {
			return
		}
		f := p.outlineFace(t.Face)
		if f == nil || f.Upem() == 0 {
			return
		}
		k := t.Size / float64(f.Upem())
		for i, g := range t.Glyphs {
			o, gy := f.outline(g.GID), y+t.Origin.Y+t.GlyphY(i)
			ink[0], ink[1] = min(ink[0], gy-float64(o.yMax*k)), max(ink[1], gy-float64(o.yMin*k))
		}
	}
	for _, it := range l.items {
		if it.atomic != nil {
			ink = [2]float64{math.Inf(-1), math.Inf(1)}
			break
		}
		if it.box == nil {
			continue
		}
		_, oy := inlineOffset(it.box.parent)
		add(it.text, oy)
		for _, m := range p.e.markRuns(it) {
			add(&m, oy)
		}
	}
	if p.inks == nil {
		p.inks = map[*lineBox][2]float64{}
	}
	p.inks[l] = ink
	return ink
}

// descends reports whether a is d or lies inside it.
func descends(a, d *box) bool {
	for ; a != nil; a = a.parent {
		if a == d {
			return true
		}
	}
	return false
}

// maxHeldSegments bounds the outline segments a [glyphFace] keeps, 28 bytes
// each: past it the face forgets those it holds and reads on.
const maxHeldSegments = 1 << 16

// glyphFace is a parsed font program and the outlines of its glyphs read so
// far.
type glyphFace struct {
	*gofont.Face
	glyphs map[uint16]*glyphOutline
	held   int
}

// glyphOutline is the outline of a glyph in font units, y up, and the
// lowest and highest of its points, control points included: 0 and 0
// without segments.
type glyphOutline struct {
	segments   []opentype.Segment
	yMin, yMax float64
}

// outline returns the outline of glyph gid, without segments for a glyph
// that has none.
func (f *glyphFace) outline(gid uint16) *glyphOutline {
	if o, ok := f.glyphs[gid]; ok {
		return o
	}
	o := &glyphOutline{}
	if data, ok := f.GlyphData(gofont.GID(gid)).(gofont.GlyphOutline); ok {
		o.segments = data.Segments
	}
	first := true
	for i := range o.segments {
		for _, a := range o.segments[i].ArgsSlice() {
			y := float64(a.Y)
			if first {
				o.yMin, o.yMax, first = y, y, false
				continue
			}
			o.yMin, o.yMax = min(o.yMin, y), max(o.yMax, y)
		}
	}
	if f.glyphs == nil || f.held+len(o.segments) > maxHeldSegments {
		f.glyphs, f.held = map[uint16]*glyphOutline{}, 0
	}
	f.glyphs[gid] = o
	f.held += len(o.segments)
	return o
}

// outlineFace returns the parsed program of the typeset face cf, nil when
// it does not parse; each face is parsed once per layout.
func (p *painter) outlineFace(cf *typeset.Face) *glyphFace { return p.e.outlineFace(cf) }

// outlineFace returns the parsed program of the typeset face cf, nil when
// it does not parse; each face is parsed once per layout.
func (e *engine) outlineFace(cf *typeset.Face) *glyphFace {
	if f, ok := e.outlines[cf]; ok {
		return f
	}
	if e.outlines == nil {
		e.outlines = map[*typeset.Face]*glyphFace{}
	}
	var f *glyphFace
	if face, err := gofont.ParseTTF(opentype.NewSlicedResource(cf.Program)); err == nil {
		f = &glyphFace{Face: face}
	} else if lg := e.opts.Logger; lg != nil {
		// The text stack shaped with this program, so it parses; one that
		// does not adds no glyph outline, as a face without outlines.
		lg.Debug("layout: face without outlines", slog.Any("error", err))
	}
	e.outlines[cf] = f
	return f
}

// appendGlyph appends the outline of glyph gid of f, drawn at size k
// points per font unit with its origin at x, y and slanted by skew, to
// ops. Quadratic segments become the cubic Béziers they equal.
func appendGlyph(ops []typeset.PathOp, f *glyphFace, gid uint16, x, y, k, hs, skew float64) []typeset.PathOp {
	pt := func(s opentype.SegmentPoint) typeset.Point {
		up := float64(float64(s.Y) * k)
		return typeset.Point{X: x + float64(hs*float64(s.X)*k) + float64(skew*up), Y: y - up}
	}
	var last typeset.Point
	open := false
	for _, s := range f.outline(gid).segments {
		switch s.Op {
		case opentype.SegmentOpMoveTo:
			if open {
				ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
			}
			last = pt(s.Args[0])
			ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{last}})
			open = true
		case opentype.SegmentOpLineTo:
			last = pt(s.Args[0])
			ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{last}})
		case opentype.SegmentOpQuadTo:
			c, to := pt(s.Args[0]), pt(s.Args[1])
			c1 := typeset.Point{X: last.X + 2*(c.X-last.X)/3, Y: last.Y + 2*(c.Y-last.Y)/3}
			c2 := typeset.Point{X: to.X + 2*(c.X-to.X)/3, Y: to.Y + 2*(c.Y-to.Y)/3}
			ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{c1, c2, to}})
			last = to
		case opentype.SegmentOpCubeTo:
			last = pt(s.Args[2])
			ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{pt(s.Args[0]), pt(s.Args[1]), last}})
		}
	}
	if open {
		ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	}
	return ops
}
