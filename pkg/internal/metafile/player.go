package metafile

import (
	"container/heap"
	"context"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/dib"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// pixelPoints is the points a set pixel, or a rectangle of a clip, is
// charged: the ops of the square it fills.
const pixelPoints = 5

// maxObjects is the most entries an object table has: an EMF header states
// its table in 16 bits ([MS-EMF] 2.2.9) and a WMF header too ([MS-WMF]
// 2.3.2.2). An object past it is malformed.
const maxObjects = 1 << 16

// maxWarnings caps the distinct warnings a picture records: one more says
// that others follow. Anti-DoS guard, not spec-mandated: some messages quote a value of
// the file, such as a raster operation, which a file can vary at will.
const maxWarnings = 32

// savedCost is the bytes a saved device context costs the conversion's budget
// until it is restored or the picture ends.
const savedCost = 384

// pointCost is the bytes a path point costs the conversion's budget while
// the document holds it: a typeset.PathOp is three points of two float64.
const pointCost = 56

// Options are what a picture draws with.
type Options struct {
	// Fonts shapes the picture's text; nil leaves text out with a warning.
	Fonts *text.Fonts
	// Fallback is the font fallback rule of the conversion's format.
	Fallback text.Fallback
	// Standalone marks a picture that is a file of its own, no document
	// stating its size: a WMF without a placeable record then takes the
	// size [player.unsizedInch] gives it.
	Standalone bool
}

// player plays the records of one picture into fragments in the device
// units of its frame. It is built for one call of [Parse] and does not
// outlive it.
type player struct {
	ctx  context.Context
	opts Options
	// held is what the picture's points, fragments and clip groups were
	// charged ([Picture.Held]).
	held int64

	dc    *dc
	saved []*dc
	objs  []object
	// free holds the indexes of the table's slots freed or skipped, the
	// lowest first; an index whose slot was filled since is stale.
	free freeSlots

	// pxPerMM is the reference device's resolution, the device units of a
	// millimetre, across and down ([MS-EMF] 2.2.9).
	pxPerMM pt
	// device and mm are the reference device's size in pixels and in
	// millimetres, zero for a WMF or a header that states none.
	device, mm pt
	// wmf marks a WMF, whose logical units map to its frame through the
	// window alone; ref is that frame.
	wmf bool
	ref box
	// reach is how far from the origin, in device units, the area kept
	// around excluded rectangles reaches ([reachOf]).
	reach float64
	// title is the picture's ([Picture.Title]).
	title string

	// path is the path a BEGINPATH record opened, in device units; inPath
	// is set until its ENDPATH.
	path   []typeset.PathOp
	inPath bool
	// open marks a figure of path started and not closed.
	open bool

	out emitter
	xor xorMask
	// lastFill and lastStroke are the last flat fill and stroke made,
	// which the shapes they paint share.
	lastFill   *typeset.Fill
	lastStroke *typeset.Stroke
	// patterns are the pattern fills made, each shared by the shapes it
	// paints.
	patterns map[patternKey]*typeset.Fill
	// bitmaps are the bitmaps encoded, each shared by the records that
	// draw it.
	bitmaps map[bitmapKey]drawnBitmap
	// pixels counts what the picture's bitmaps decoded ([bitmapPictures]).
	pixels int64
	// stroked is a run of LINETO strokes being joined into one path, nil
	// when none is.
	stroked *typeset.Path
	strokeA pt

	drawn box
	any   bool
	// fatal is the error that ended the picture: the context's or the
	// budget's, which end the conversion too.
	fatal  error
	warns  []typeset.Warning
	warned map[string]bool
	done   bool
}

func newPlayer(ctx context.Context, opts Options) *player {
	return &player{ctx: ctx, opts: opts, dc: newDC(), pxPerMM: pt{X: 96 / 25.4, Y: 96 / 25.4}, warned: map[string]bool{}}
}

// warn records a warning once per message.
func (p *player) warn(code warn.Code, effect warn.Effect, msg string) {
	if p.warned[msg] || len(p.warns) > maxWarnings {
		return
	}
	if len(p.warns) == maxWarnings {
		code, effect, msg = warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("more is left out of the picture, or drawn otherwise, than the %d warnings before this one say", maxWarnings)
	}
	p.warned[msg] = true
	p.warns = append(p.warns, typeset.Warning{Code: code, Effect: effect, Message: msg})
}

// malformed ends the picture at a record that does not read, keeping what
// was drawn before it.
func (p *player) malformed(what string) {
	p.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a malformed %s ends the picture; what follows it is left out", what))
	p.done = true
}

// unsupported reports a record kind that is not drawn.
func (p *player) unsupported(what string) {
	p.warn(warn.ContentUnsupported, warn.Omitted, what+" records are not drawn")
}

// ignored reports a record kind that changes how the records after it
// draw, and is not applied.
func (p *player) ignored(what string) {
	p.approximated(what + " records are not applied")
}

// approximated reports what draws otherwise than its records ask.
func (p *player) approximated(msg string) {
	p.warn(warn.ContentUnsupported, warn.Approximated, msg)
}

// skipped reports a record that does not read and is left out alone.
func (p *player) skipped(what string) {
	p.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a malformed %s record is left out", what))
}

// pageToDevice returns the transform from page space to device space
// ([MS-EMF] 3.1.1.1.1): the window maps onto the viewport, by the
// extents the mapping mode fixes or the records set. A WMF maps its
// window onto its frame instead, the viewport being the device's own.
func (p *player) pageToDevice() typeset.Matrix {
	d := p.dc
	var sx, sy float64
	org := d.vpOrg
	switch {
	case p.wmf:
		org = pt{X: p.ref.x0, Y: p.ref.y0}
		sx, sy = p.ref.w()/d.winExt.X, p.ref.h()/d.winExt.Y
	case d.mapMode == mmText:
		sx, sy = 1, 1
	case d.mapMode >= mmLoMetric && d.mapMode <= mmTwips:
		mm := [...]float64{mmLoMetric: 0.1, mmHiMetric: 0.01, mmLoEnglish: 0.254, mmHiEnglish: 0.0254, mmTwips: 25.4 / 1440}[d.mapMode]
		sx, sy = float64(mm*p.pxPerMM.X), -float64(mm*p.pxPerMM.Y)
	default:
		sx, sy = d.vpExt.X/d.winExt.X, d.vpExt.Y/d.winExt.Y
		if d.mapMode == mmIsotropic {
			s := min(math.Abs(sx), math.Abs(sy))
			sx, sy = math.Copysign(s, sx), math.Copysign(s, sy)
		}
	}
	if math.IsNaN(sx) || math.IsInf(sx, 0) || sx == 0 {
		sx = 1
	}
	if math.IsNaN(sy) || math.IsInf(sy, 0) || sy == 0 {
		sy = 1
	}
	return typeset.Matrix{A: sx, D: sy, E: org.X - float64(d.winOrg.X*sx), F: org.Y - float64(d.winOrg.Y*sy)}
}

// maxScale bounds each entry of the transform from logical to device
// units: a transform past it draws as the identity, as a transform of no
// finite value does. Overflow guard, not spec-mandated: logical
// coordinates are 32-bit integers ([MS-EMF] 2.2.21), so a point mapped by
// such a transform, its pen width and its arcs stay finite, where world
// transforms that scale without bound reach infinity in the products;
// a real picture scales by a few thousand at most.
const maxScale = 1 << 40

// matrix returns the transform from logical units to device units: the
// world transform, then the page's mapping ([MS-EMF] 3.1.1.1). A
// transform of an entry past [maxScale] is the identity.
func (p *player) matrix() typeset.Matrix {
	m := then(p.dc.world, p.pageToDevice())
	if !boundedMatrix(m, maxScale) {
		p.approximated("a transform out of range is not applied")
		return typeset.Identity
	}
	return m
}

// devicePoints maps logical points to device units, charging them; it returns
// nil once the budget refuses them.
func (p *player) devicePoints(m typeset.Matrix, pts []pt) []pt {
	if !p.charge(len(pts)) {
		return nil
	}
	out := make([]pt, len(pts))
	for i, q := range pts {
		out[i] = apply(m, q)
	}
	return out
}

// charge charges n more points to the conversion's memory budget, reporting
// false and ending the conversion past it.
func (p *player) charge(n int) bool { return p.hold(int64(n) * pointCost) }

// hold charges n more bytes the picture's fragments hold to the conversion's
// memory budget, reporting false and ending the conversion past it.
func (p *player) hold(n int64) bool {
	if b := limits.BudgetFrom(p.ctx); !b.Take(1, n, "metafile paths") {
		p.done, p.fatal = true, b.Err()
		return false
	}
	p.held += n
	return true
}

// canceled reports whether the context ended, which ends the picture and the
// conversion. The loops over the items of one record call it with the item's
// index i, and it looks at the context every 1024.
func (p *player) canceled(i int) bool {
	if i%1024 != 0 {
		return false
	}
	err := p.ctx.Err()
	if err != nil {
		p.done, p.fatal = true, err
	}
	return err != nil
}

// fragmentCost is the bytes a fragment of the picture costs the
// conversion's budget while the document holds it, its points aside: the
// path, its fill or stroke, and its slot in the content that holds it.
//
// # Corpus evidence
//
//   - probe, emf: 50,000 rectangles hold 502 bytes of live heap a
//     record, 224 of them in their points (TestParse_ChargesWhatItDraws).
const fragmentCost = 320

// clipGroupCost is the bytes a group that clips the fragments drawn under
// one clip costs the conversion's budget, its clip path's points
// included: a clip changed before each shape opens one a shape.
//
// # Corpus evidence
//
//   - probe, emf: 50,000 rectangles each under its own clip rectangle
//     hold 1,019 bytes of live heap a record, 224 of them in the
//     rectangle's points (TestParse_ChargesWhatItDraws).
const clipGroupCost = 640

// emit adds f to the picture under the current clip, charging it and the
// groups its clip opens to the conversion's memory budget; past the
// budget the picture ends, and the conversion with it.
func (p *player) emit(f typeset.Fragment) {
	groups := p.out.add(f, p.dc.clip)
	if p.fatal != nil {
		return
	}
	p.hold(fragmentCost + int64(groups)*clipGroupCost)
}

// extend grows the drawn area by the device point q.
func (p *player) extend(q pt) {
	if !p.any {
		p.drawn, p.any = box{q.X, q.Y, q.X, q.Y}, true
		return
	}
	p.drawn = box{min(p.drawn.x0, q.X), min(p.drawn.y0, q.Y), max(p.drawn.x1, q.X), max(p.drawn.y1, q.Y)}
}

// stroke returns the stroke the selected pen paints in device units under
// the logical-to-device transform m, nil for a null pen or under [r2Nop]:
// the last one returned when it paints alike, as [player.flatFill].
func (p *player) stroke(m typeset.Matrix) *typeset.Stroke {
	pn := p.dc.pen
	if pn == nil || pn.style&psStyleMask == psNull || p.dc.rop2 == r2Nop {
		return nil
	}
	scale := meanScale(m)
	w := float64(pn.width * scale)
	geometric := pn.style&psGeometric != 0
	if pn.width <= 1 && !geometric {
		// A cosmetic pen draws one device pixel wide ([MS-EMF] 2.2.20).
		w = 1
	}
	s := typeset.Stroke{Color: pn.color, Width: w, Cap: typeset.RoundCap, Join: typeset.RoundJoin, Miter: max(p.dc.miter, 1)}
	switch pn.style & psEndcapMask {
	case psEndcapSq:
		s.Cap = typeset.SquareCap
	case psEndcapFlat:
		s.Cap = typeset.ButtCap
	}
	switch pn.style & psJoinMask {
	case psJoinBevel:
		s.Join = typeset.BevelJoin
	case psJoinMiter:
		s.Join = typeset.MiterJoin
	}
	unit := max(w, 1)
	var pattern []float64
	switch pn.style & psStyleMask {
	case psDash:
		pattern = []float64{3, 1}
	case psDot, psAlternate:
		pattern = []float64{1, 1}
	case psDashDot:
		pattern = []float64{3, 1, 1, 1}
	case psDashDotDot:
		pattern = []float64{3, 1, 1, 1, 1, 1}
	case psUserStyle:
		for _, d := range pn.dash {
			s.Dash = append(s.Dash, max(float64(d*scale), 0))
		}
		if !usableDash(s.Dash) {
			s.Dash = nil
		}
	}
	for _, d := range pattern {
		s.Dash = append(s.Dash, float64(d*unit))
	}
	if len(s.Dash) > 0 && s.Cap == typeset.RoundCap && pn.style&psStyleMask != psUserStyle {
		s.Cap = typeset.ButtCap
	}
	if !sameStroke(p.lastStroke, &s) {
		next := s // the heap holds the strokes kept alone
		p.lastStroke = &next
	}
	return p.lastStroke
}

// usableDash reports whether a dash array draws: some length positive.
func usableDash(d []float64) bool {
	for _, v := range d {
		if v > 0 {
			return true
		}
	}
	return false
}

// fill returns the fill the selected brush paints, nil for a null brush or
// under [r2Nop].
func (p *player) fill() *typeset.Fill {
	b := p.dc.brush
	if b == nil || p.dc.rop2 == r2Nop {
		return nil
	}
	if b.style == bsNull {
		return nil
	}
	switch b.style {
	case bsHatched:
		return p.hatchFill(b.hatch, b.color, p.dc.fillRule)
	case bsPattern, bsDIBPattern, bsDIBPatternPT:
		p.monoPattern(b)
		if b.pattern == nil {
			return p.flatFill(b.color)
		}
		return p.patternFill(patternKey{rule: p.dc.fillRule, picture: b.pattern}, func() *typeset.Tiling {
			w, h := float64(b.pattern.Width), float64(b.pattern.Height)
			return &typeset.Tiling{
				Content: []typeset.Fragment{&typeset.Image{Rect: typeset.Rect{Width: w, Height: h}, Source: b.pattern}},
				Width:   w, Height: h, XStep: w, YStep: h, Transform: typeset.Identity,
			}
		})
	}
	return p.flatFill(b.color)
}

// patternKey tells the pattern fills of a picture apart: the bitmap picture,
// or, when it is nil, the hatch in color over bk, nothing under it when
// opaque is unset.
type patternKey struct {
	rule      typeset.FillRule
	picture   *typeset.ImageSource
	hatch     uint32
	color, bk typeset.Color
	opaque    bool
}

// hatchFill returns the fill of a hatch style in the colour c over the
// context's background, under rule.
func (p *player) hatchFill(style uint32, c typeset.Color, rule typeset.FillRule) *typeset.Fill {
	bg := p.hatchBackground()
	k := patternKey{rule: rule, hatch: style, color: c, opaque: bg != nil}
	if bg != nil {
		k.bk = *bg
	}
	return p.patternFill(k, func() *typeset.Tiling { return hatchTiling(style, c, bg) })
}

// patternFill returns the fill k names, its tiling made by tiling and charged
// to the conversion's budget the first time.
func (p *player) patternFill(k patternKey, tiling func() *typeset.Tiling) *typeset.Fill {
	if f, ok := p.patterns[k]; ok {
		return f
	}
	f := &typeset.Fill{Rule: k.rule, Tiling: tiling()}
	if !p.hold(typeset.FragmentCost(&typeset.Path{Fill: f})) {
		return f
	}
	if p.patterns == nil {
		p.patterns = map[patternKey]*typeset.Fill{}
	}
	p.patterns[k] = f
	return f
}

// flatFill returns the fill of the colour c: the last one returned when it
// paints alike, which the shapes drawn one after the other then share.
func (p *player) flatFill(c typeset.Color) *typeset.Fill {
	if f := p.lastFill; f == nil || f.Rule != p.dc.fillRule || f.Color != c {
		p.lastFill = &typeset.Fill{Rule: p.dc.fillRule, Color: c}
	}
	return p.lastFill
}

// patternBrush returns the brush of a device-independent bitmap, a
// monochrome one painted in the context's colours when mono is set, and
// false when the bitmap ends the picture. A bitmap that does not decode
// leaves a brush of the text colour, with a warning.
func (p *player) patternBrush(bmi, bits []byte, usage uint32, mono bool) (*brush, bool) {
	b := &brush{style: bsDIBPatternPT, color: p.dc.textColor}
	if mono {
		if d, err := dib.Parse(bmi, bits, usage); err == nil && d.Monochrome() {
			b.mono = &monoPattern{bmi: bmi, bits: bits}
			return b, true
		}
	}
	src, err := p.bitmap(bmi, bits, usage, nil, pixelOps{})
	if err != nil && p.stop(err) {
		return nil, false
	}
	b.pattern = src
	return b, true
}

// monoPattern makes the pattern of a brush of two colours in the context's,
// unless it is made in them already.
func (p *player) monoPattern(b *brush) {
	m, d := b.mono, p.dc
	if m == nil || b.pattern != nil && m.text == d.textColor && m.bk == d.bkColor {
		return
	}
	src, err := p.bitmap(m.bmi, m.bits, 0, nil, pixelOps{mono: &[2]typeset.Color{d.textColor, d.bkColor}})
	if err != nil {
		p.stop(err)
	}
	b.pattern, b.color, m.text, m.bk = src, d.textColor, d.textColor, d.bkColor
	if src == nil {
		b.mono = nil
	}
}

// checkROP2 reports a binary raster operation other than a copy ([MS-WMF]
// 2.1.1.2), under which pens and brushes draw as copies all the same.
func (p *player) checkROP2() {
	if p.dc.rop2 != r2CopyPen {
		p.approximatedROP2(p.dc.rop2)
	}
}

// approximatedROP2 warns of pens and brushes drawn as copies under the
// binary raster operation op.
func (p *player) approximatedROP2(op int) {
	p.approximated(fmt.Sprintf("lines and fills under the raster operation %d are drawn over what lies beneath them", op))
}

// hatchBackground returns the colour a hatched brush fills between its
// lines, nil under the transparent background mode ([MS-EMF] 2.1.4).
func (p *player) hatchBackground() *typeset.Color {
	if p.dc.bkMode != bkOpaque {
		return nil
	}
	c := p.dc.bkColor
	return &c
}

// hatchCell is the side of a hatch pattern's cell, in device units: GDI
// draws hatches on an 8 by 8 pixel grid.
const hatchCell = 8

// hatchTiling returns the tiling of a hatch style ([MS-WMF] 2.1.1.12) in
// the colour c over the background bg, nil for none.
func hatchTiling(style uint32, c typeset.Color, bg *typeset.Color) *typeset.Tiling {
	const s = hatchCell
	line := func(x0, y0, x1, y1 float64) typeset.Fragment {
		return &typeset.Path{
			Ops: []typeset.PathOp{
				{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x0, Y: y0}}},
				{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x1, Y: y1}}},
			},
			Stroke: &typeset.Stroke{Color: c, Width: 1, Cap: typeset.SquareCap},
		}
	}
	var content []typeset.Fragment
	if bg != nil {
		content = append(content, &typeset.Path{Ops: rectOps(box{0, 0, s, s}), Fill: &typeset.Fill{Color: *bg}})
	}
	h := line(0, s/2, s, s/2)
	v := line(s/2, 0, s/2, s)
	f := line(0, 0, s, s)
	b := line(0, s, s, 0)
	switch style {
	case 0:
		content = append(content, h)
	case 1:
		content = append(content, v)
	case 2:
		content = append(content, f)
	case 3:
		content = append(content, b)
	case 4:
		content = append(content, h, v)
	default:
		content = append(content, f, b)
	}
	return &typeset.Tiling{Content: content, Width: s, Height: s, XStep: s, YStep: s, Transform: typeset.Identity}
}

// emitShape paints the device-unit path ops: filled when closed is set and
// the brush paints, stroked when the pen does. Inside a path bracket it
// adds the ops to the path instead.
func (p *player) emitShape(ops []typeset.PathOp, closed bool) {
	if len(ops) == 0 {
		return
	}
	if p.inPath {
		p.path = append(p.path, ops...)
		p.open = !closed
		return
	}
	var f *typeset.Fill
	if closed {
		f = p.fill()
	}
	m := p.matrix()
	s := p.stroke(m)
	if d := p.pixelCenter(m); d != 0 && !closed {
		for i := range ops {
			for j := range ops[i].P {
				ops[i].P[j].X += d
				ops[i].P[j].Y += d
			}
		}
	}
	p.shape(ops, f, s)
}

// pixelCenter returns how far right and down the selected pen's lines are
// drawn from their device points under the transform m: half a pixel for a
// line one pixel wide drawn in device units, which covers the pixels its
// points name, so runs through their centers ([MS-EMF] 2.2.20). An outline
// with an inside is left on its points, and so is a line scaled to the
// device.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/fdo77759.docx and fdo79969_xlsb.docx:
//     Excel's previews of a sheet draw each grid line as a pen line and as
//     a filled rectangle one pixel high, which Word prints one over the
//     other.
func (p *player) pixelCenter(m typeset.Matrix) float64 {
	if pn := p.dc.pen; pn == nil || pn.width > 1 || pn.style&psGeometric != 0 || meanScale(m) != 1 {
		return 0
	}
	return 0.5
}

// shape paints the device-unit path ops with the fill f and the stroke s of
// the selected pen, either nil for none.
func (p *player) shape(ops []typeset.PathOp, f *typeset.Fill, s *typeset.Stroke) {
	switch {
	case f == nil && s == nil:
	case s != nil && p.dc.pen.hatch != nil:
		if f != nil {
			p.paint(&typeset.Path{Ops: ops, Fill: f})
		}
		p.checkROP2()
		p.strokeHatch(ops, s)
	default:
		before, path := p.out, &typeset.Path{Ops: ops, Fill: f, Stroke: s}
		p.paint(path)
		p.followXOR(path, before)
	}
}

// strokeHatch paints the stroke s of ops in the selected pen's hatch: the
// hatch over the box the stroke covers, masked by the stroke.
func (p *player) strokeHatch(ops []typeset.PathOp, s *typeset.Stroke) {
	b := opsBox(ops)
	// A miter reaches its limit times half the width past its corner (ISO
	// 32000-1, 8.4.3.5), a square cap less than the width past its end.
	d := float64(s.Width * max(s.Miter/2, 1))
	b = box{b.x0 - d, b.y0 - d, b.x1 + d, b.y1 + d}
	p.extend(pt{X: b.x0 + d, Y: b.y0 + d})
	p.extend(pt{X: b.x1 - d, Y: b.y1 - d})
	pn := p.dc.pen
	g := &typeset.Group{
		Transform:    typeset.Identity,
		Transparency: &typeset.TransparencyGroup{Mask: &typeset.SoftMask{Kind: typeset.MaskAlpha, Content: []typeset.Fragment{&typeset.Path{Ops: ops, Stroke: s}}}},
		Content:      []typeset.Fragment{&typeset.Path{Ops: rectOps(b), Fill: p.hatchFill(*pn.hatch, pn.color, typeset.NonZero)}},
	}
	// The group, its mask and its pattern hold more than the path
	// [player.emit] counts.
	if !p.hold(typeset.FragmentCost(g)) {
		return
	}
	p.flushStroke()
	p.emit(g)
}

// opsBox returns the box around the points of ops.
func opsBox(ops []typeset.PathOp) box {
	b := box{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, op := range ops {
		n := 1
		switch op.Kind {
		case typeset.ClosePath:
			n = 0
		case typeset.CurveTo:
			n = 3
		case typeset.MoveTo, typeset.LineTo:
		}
		for _, q := range op.P[:n] {
			b = box{min(b.x0, q.X), min(b.y0, q.Y), max(b.x1, q.X), max(b.y1, q.Y)}
		}
	}
	return b
}

// paint adds a path to the picture under the current clip.
func (p *player) paint(path *typeset.Path) {
	p.flushStroke()
	for _, op := range path.Ops {
		n := 1
		if op.Kind == typeset.CurveTo {
			n = 3
		}
		for i := range n {
			if op.Kind != typeset.ClosePath {
				p.extend(op.P[i])
			}
		}
	}
	p.emit(path)
}

// polyOps returns the ops of a polyline or polygon through the device
// points pts.
func polyOps(pts []pt, closed bool) []typeset.PathOp {
	if len(pts) == 0 {
		return nil
	}
	ops := make([]typeset.PathOp, 0, len(pts)+1)
	ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{pts[0]}})
	for _, q := range pts[1:] {
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{q}})
	}
	if closed {
		ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	}
	return ops
}

// polyline draws or adds to the path the logical points pts.
func (p *player) polyline(pts []pt, closed bool) {
	if len(pts) < 2 && !p.inPath {
		return
	}
	d := p.devicePoints(p.matrix(), pts)
	if d == nil {
		return
	}
	p.emitShape(polyOps(d, closed), closed)
}

// polyPolygon draws polys as one path: polygons that fill as one shape under
// the fill rule, or, when closed is not set, polylines stroked unfilled.
func (p *player) polyPolygon(polys [][]pt, closed bool) {
	m := p.matrix()
	var ops []typeset.PathOp
	for i, poly := range polys {
		if p.canceled(i) {
			return
		}
		d := p.devicePoints(m, poly)
		if d == nil {
			return
		}
		ops = append(ops, polyOps(d, closed)...)
	}
	p.emitShape(ops, closed)
}

// lineTo draws from the current position to q, or adds the segment to the
// path; consecutive strokes with nothing changed between them join into
// one path.
func (p *player) lineTo(q pt) {
	m := p.matrix()
	a, b := apply(m, p.dc.cur), apply(m, q)
	p.dc.cur = q
	if !p.charge(1) {
		return
	}
	if p.inPath {
		if !p.open {
			p.path = append(p.path, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{a}})
			p.open = true
		}
		p.path = append(p.path, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{b}})
		return
	}
	s := p.stroke(m)
	if s == nil {
		return
	}
	p.checkROP2()
	d := p.pixelCenter(m)
	a, b = pt{X: a.X + d, Y: a.Y + d}, pt{X: b.X + d, Y: b.Y + d}
	if p.stroked != nil && p.strokeA == a && sameStroke(p.stroked.Stroke, s) && p.out.clip == p.dc.clip {
		p.stroked.Ops = append(p.stroked.Ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{b}})
		p.strokeA = b
		p.extend(b)
		return
	}
	p.flushStroke()
	path := &typeset.Path{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{a}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{b}},
	}, Stroke: s}
	if p.dc.pen.hatch != nil {
		p.strokeHatch(path.Ops, s)
		return
	}
	p.extend(a)
	p.extend(b)
	p.emit(path)
	p.stroked, p.strokeA = path, b
}

// flushStroke ends the run of joined LINETO strokes.
func (p *player) flushStroke() { p.stroked = nil }

// sameStroke reports whether two strokes paint alike.
func sameStroke(a, b *typeset.Stroke) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Color != b.Color || a.Width != b.Width || a.Cap != b.Cap || a.Join != b.Join || a.Miter != b.Miter || len(a.Dash) != len(b.Dash) {
		return false
	}
	for i := range a.Dash {
		if a.Dash[i] != b.Dash[i] {
			return false
		}
	}
	return true
}

// moveTo sets the current position; inside a path it starts a figure.
func (p *player) moveTo(q pt) {
	p.dc.cur = q
	if p.inPath {
		p.open = false
	}
}

// boxPath returns the device ops of the logical rectangle b.
func (p *player) boxPath(b box) []typeset.PathOp {
	m := p.matrix()
	d := p.devicePoints(m, []pt{{X: b.x0, Y: b.y0}, {X: b.x1, Y: b.y0}, {X: b.x1, Y: b.y1}, {X: b.x0, Y: b.y1}})
	return polyOps(d, true)
}

// rectangle draws the logical rectangle b ([MS-EMF] 2.3.5.34).
func (p *player) rectangle(b box) {
	p.emitShape(p.boxPath(b.norm()), true)
}

// ellipse draws the ellipse inscribed in the logical box b ([MS-EMF]
// 2.3.5.5).
func (p *player) ellipse(b box) {
	b = b.norm()
	c := pt{X: float64((b.x0 + b.x1) / 2), Y: float64((b.y0 + b.y1) / 2)}
	rx, ry := b.w()/2, b.h()/2
	ops := append([]typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{ellipsePoint(c, rx, ry, 0)}}}, arcSegments(c, rx, ry, 0, 2*math.Pi)...)
	ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	p.emitShape(p.mapOps(ops), true)
}

// roundRect draws the logical rectangle b with corners rounded by
// ellipses of width cw and height ch ([MS-EMF] 2.3.5.33).
func (p *player) roundRect(b box, cw, ch float64) {
	b = b.norm()
	rx, ry := min(math.Abs(cw)/2, b.w()/2), min(math.Abs(ch)/2, b.h()/2)
	if rx <= 0 || ry <= 0 {
		p.rectangle(b)
		return
	}
	ops := make([]typeset.PathOp, 0, 13)
	ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: b.x1 - rx, Y: b.y0}}})
	ops = append(ops, arcSegments(pt{X: b.x1 - rx, Y: b.y0 + ry}, rx, ry, math.Pi/2, -math.Pi/2)...)
	ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: b.x1, Y: b.y1 - ry}}})
	ops = append(ops, arcSegments(pt{X: b.x1 - rx, Y: b.y1 - ry}, rx, ry, 0, -math.Pi/2)...)
	ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: b.x0 + rx, Y: b.y1}}})
	ops = append(ops, arcSegments(pt{X: b.x0 + rx, Y: b.y1 - ry}, rx, ry, -math.Pi/2, -math.Pi/2)...)
	ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: b.x0, Y: b.y0 + ry}}})
	ops = append(ops, arcSegments(pt{X: b.x0 + rx, Y: b.y0 + ry}, rx, ry, math.Pi, -math.Pi/2)...)
	ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	p.emitShape(p.mapOps(ops), true)
}

// mapOps maps logical path ops to device units.
func (p *player) mapOps(ops []typeset.PathOp) []typeset.PathOp {
	if !p.charge(len(ops)) {
		return nil
	}
	m := p.matrix()
	out := make([]typeset.PathOp, len(ops))
	for i, op := range ops {
		out[i].Kind = op.Kind
		for k := range 3 {
			out[i].P[k] = apply(m, op.P[k])
		}
	}
	return out
}

// The kinds of arc record ([MS-EMF] 2.3.5.2 ARC, 2.3.5.4 CHORD, 2.3.5.32
// PIE, 2.3.5.3 ARCTO).
const (
	arcOpen = iota
	arcChord
	arcPie
	arcTo
)

// arc draws the arc of the ellipse inscribed in the logical box b from the
// ray through start to the ray through end, in the context's arc
// direction, as an open arc, a chord, a pie, or an arc joined to the
// current position that moves it to the arc's end.
func (p *player) arc(b box, start, end pt, kind int) {
	b = b.norm()
	c := pt{X: float64((b.x0 + b.x1) / 2), Y: float64((b.y0 + b.y1) / 2)}
	rx, ry := b.w()/2, b.h()/2
	if rx <= 0 || ry <= 0 {
		return
	}
	t0, t1 := rayAngle(c, rx, ry, start), rayAngle(c, rx, ry, end)
	ccw := p.dc.arcDir != adClockwise
	if p.dc.graphicsMode != gmAdvanced && det(p.matrix()) < 0 {
		// Under the compatible graphics mode the direction is the one the
		// device shows ([MS-EMF] 2.3.11.1 SETARCDIRECTION).
		ccw = !ccw
	}
	sweep := t1 - t0
	if ccw {
		for sweep <= 0 {
			sweep += 2 * math.Pi
		}
	} else {
		for sweep >= 0 {
			sweep -= 2 * math.Pi
		}
	}
	sp := ellipsePoint(c, rx, ry, t0)
	var ops []typeset.PathOp
	if kind == arcTo {
		ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{p.dc.cur}}, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{sp}})
	} else {
		ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{sp}})
	}
	ops = append(ops, arcSegments(c, rx, ry, t0, sweep)...)
	switch kind {
	case arcChord:
		ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	case arcPie:
		ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{c}}, typeset.PathOp{Kind: typeset.ClosePath})
	case arcTo:
		p.dc.cur = ellipsePoint(c, rx, ry, t0+sweep)
	}
	dev := p.mapOps(ops)
	if kind == arcTo && p.inPath && p.open && len(dev) > 0 {
		dev = dev[1:]
	}
	p.emitShape(dev, kind == arcChord || kind == arcPie)
}

// angleArc draws a line from the current position to the start of the
// circular arc of centre c and radius r, from start degrees through
// sweep degrees counterclockwise, and moves the current position to its
// end ([MS-EMF] 2.3.5.1).
func (p *player) angleArc(c pt, r, start, sweep float64) {
	if r <= 0 {
		return
	}
	if math.Abs(sweep) > 360 {
		// The turns past the first cover it, and the arc ends where the
		// last does.
		sweep = math.Copysign(360, sweep) + math.Mod(sweep, 360)
	}
	t0 := start * math.Pi / 180
	sw := sweep * math.Pi / 180
	sp := ellipsePoint(c, r, r, t0)
	ops := make([]typeset.PathOp, 0, 7)
	ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{p.dc.cur}}, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{sp}})
	ops = append(ops, arcSegments(c, r, r, t0, sw)...)
	p.dc.cur = ellipsePoint(c, r, r, t0+sw)
	dev := p.mapOps(ops)
	if p.inPath && p.open && len(dev) > 0 {
		dev = dev[1:]
	}
	p.emitShape(dev, false)
}

// bezier draws or adds to the path the cubic Bézier curves through the
// logical points pts: a start point then three points a curve, or, when
// from is set, curves that start at the current position, which moves to
// their end ([MS-EMF] 2.3.5.16, 2.3.5.18).
func (p *player) bezier(pts []pt, from bool) {
	var all []pt
	if from {
		all = append([]pt{p.dc.cur}, pts...)
	} else {
		all = pts
	}
	if len(all) < 4 {
		return
	}
	n := (len(all) - 1) / 3
	all = all[:1+3*n]
	if from {
		p.dc.cur = all[len(all)-1]
	}
	d := p.devicePoints(p.matrix(), all)
	if d == nil {
		return
	}
	ops := make([]typeset.PathOp, 0, n+1)
	if !from || !p.inPath || !p.open {
		ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{d[0]}})
	}
	for i := range n {
		ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{d[1+3*i], d[2+3*i], d[3+3*i]}})
	}
	p.emitShape(ops, false)
}

// polyTo draws lines from the current position through the logical points
// pts and moves the current position to the last ([MS-EMF] 2.3.5.20).
func (p *player) polyTo(pts []pt) {
	if len(pts) == 0 {
		return
	}
	if !p.inPath {
		all := append([]pt{p.dc.cur}, pts...)
		p.dc.cur = pts[len(pts)-1]
		p.polyline(all, false)
		return
	}
	for _, q := range pts {
		p.lineTo(q)
	}
}

// polyDraw draws the points pts by their types ([MS-EMF] 2.3.5.17): a
// move, a line or a Bézier point each, the close flag ending a figure.
func (p *player) polyDraw(pts []pt, types []byte) {
	const (
		closeFigure = 0x01
		lineTo      = 0x02
		bezierTo    = 0x04
		moveTo      = 0x06
	)
	m := p.matrix()
	var ops []typeset.PathOp
	// Inside a path the points go on with the figure it has open.
	started := p.inPath && p.open
	for i := 0; i < len(pts); i++ {
		t := types[i]
		switch t &^ closeFigure {
		case moveTo:
			ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{apply(m, pts[i])}})
			started = true
		case lineTo:
			if !started {
				ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{apply(m, p.dc.cur)}})
				started = true
			}
			ops = append(ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{apply(m, pts[i])}})
		case bezierTo:
			if i+2 >= len(pts) {
				i = len(pts)
				continue
			}
			if !started {
				ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{apply(m, p.dc.cur)}})
				started = true
			}
			ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{apply(m, pts[i]), apply(m, pts[i+1]), apply(m, pts[i+2])}})
			i += 2
			t = types[i]
		}
		p.dc.cur = pts[min(i, len(pts)-1)]
		if t&closeFigure != 0 && started {
			ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
		}
	}
	if !p.charge(len(ops)) {
		return
	}
	p.emitShape(ops, false)
}

// setClip intersects, replaces, unites or excludes the clip with the
// device-unit rectangles of a region, by the region mode of [MS-EMF]
// 2.1.29: RGN_AND 1, RGN_OR 2, RGN_XOR 3, RGN_DIFF 4, RGN_COPY 5.
func (p *player) setClip(rects []box, mode uint32) {
	p.flushStroke()
	switch mode {
	case 5:
		if len(rects) == 0 {
			p.dc.clip = nil
			return
		}
		p.dc.clip = nil
		p.intersectClip(rects, false)
	case 1:
		p.intersectClip(rects, false)
	case 4:
		p.intersectClip(rects, true)
	case 2, 3:
		// A union or exclusive or widens the clip: the result is drawn
		// with the region added to the rectangle the clip holds.
		if mode == 3 {
			p.approximated("a clip region combined by exclusive or is drawn as the union")
		}
		if p.dc.clip == nil {
			return
		}
		if p.dc.clip.path == nil && p.dc.clip.rect != nil {
			all := append([]box{*p.dc.clip.rect}, rects...)
			if !p.charge(pixelPoints * len(all)) {
				return
			}
			p.dc.clip = &clip{path: &typeset.Path{Ops: rectsOps(all), Fill: &typeset.Fill{Rule: typeset.NonZero}}}
			return
		}
		p.approximated("a clip region added to a clip path is drawn unclipped")
		p.dc.clip = nil
	}
}

// rectsOps returns the ops of a union of rectangles, every one wound the
// same way so that the nonzero rule fills their union.
func rectsOps(rects []box) []typeset.PathOp {
	ops := make([]typeset.PathOp, 0, 5*len(rects))
	for _, r := range rects {
		ops = append(ops, rectOps(r.norm())...)
	}
	return ops
}

// excludeReach is how far from the origin, in device units, the area kept
// around excluded rectangles reaches at least.
const excludeReach = 1e7

// reachOf returns how far that area reaches in a picture of the given frame:
// past the frame, which clips what the picture draws.
func reachOf(frame box) float64 {
	return max(excludeReach, math.Abs(frame.x0), math.Abs(frame.y0), math.Abs(frame.x1), math.Abs(frame.y1))
}

// intersectClip narrows the clip to the union of rects, or, when exclude
// is set, to what lies outside it.
func (p *player) intersectClip(rects []box, exclude bool) {
	// A clip path is kept with every fragment it clips: its corners count
	// as a path's do.
	if (exclude || len(rects) != 1) && !p.charge(pixelPoints*(len(rects)+1)) {
		return
	}
	old := p.dc.clip
	next := &clip{}
	if old != nil {
		*next = *old
	}
	if next.path != nil && (exclude || len(rects) > 1) {
		p.secondClipPath()
	}
	switch {
	case !exclude && len(rects) == 1:
		r := rects[0].norm()
		if next.rect != nil {
			r = intersect(*next.rect, r)
		}
		next.rect = &r
	case exclude:
		big := box{-p.reach, -p.reach, p.reach, p.reach}
		ops := rectOps(big)
		ops = append(ops, rectsOps(rects)...)
		next.path = &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: typeset.EvenOdd}}
	case len(rects) == 0:
		// Nothing is drawn within no region.
		next.rect = &box{}
	default:
		next.path = &typeset.Path{Ops: rectsOps(rects), Fill: &typeset.Fill{Rule: typeset.NonZero}}
	}
	p.dc.clip = next
}

// secondClipPath reports a clip narrowed by a second shape that is not one
// rectangle: the clip keeps the last alone ([clip]).
func (p *player) secondClipPath() {
	p.approximated("a clip of several shapes is drawn under the last of them")
}

// clipPath narrows the clip to the device path ops under the fill rule by
// the region mode mode.
func (p *player) clipPath(ops []typeset.PathOp, rule typeset.FillRule, mode uint32) {
	p.flushStroke()
	if len(ops) == 0 {
		return
	}
	path := &typeset.Path{Ops: ops, Fill: &typeset.Fill{Rule: rule}}
	switch mode {
	case 5:
		p.dc.clip = &clip{path: path}
	case 1:
		next := &clip{}
		if p.dc.clip != nil {
			*next = *p.dc.clip
		}
		if next.path != nil {
			p.secondClipPath()
		}
		next.path = path
		p.dc.clip = next
	default:
		p.warn(warn.ContentUnsupported, warn.Approximated, "a clip path combined other than by intersection is drawn unclipped")
		p.dc.clip = nil
	}
}

// save pushes a copy of the device context ([MS-EMF] 2.3.11 SAVEDC).
func (p *player) save() {
	if b := limits.BudgetFrom(p.ctx); !b.Take(1, savedCost, "metafile paths") {
		p.done, p.fatal = true, b.Err()
		return
	}
	c := *p.dc
	p.saved = append(p.saved, &c)
}

// restore pops the device context n saves back, the latest for -1; a
// positive n names an absolute save ([MS-EMF] 2.3.11.6 RESTOREDC).
func (p *player) restore(n int) {
	p.flushStroke()
	idx := len(p.saved) + n
	if n > 0 {
		idx = n - 1
	}
	if idx < 0 || idx >= len(p.saved) {
		return
	}
	p.dc = p.saved[idx]
	p.dropSaved(idx)
}

// dropSaved drops the device contexts saved past the first n.
func (p *player) dropSaved(n int) {
	limits.BudgetFrom(p.ctx).Release(int64(len(p.saved)-n) * savedCost)
	p.saved = p.saved[:n]
}

// object returns the object table entry i, nil when it lies past the
// table.
func (p *player) object(i uint32) *object {
	if i >= uint32(len(p.objs)) { //nolint:gosec // the table holds at most maxObjects entries
		return nil
	}
	return &p.objs[i]
}

// put stores o at index i of the table, growing the table up to
// [maxObjects].
func (p *player) put(i uint32, o object) {
	if i >= maxObjects {
		p.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("an object past the %d an object table holds is ignored", maxObjects))
		return
	}
	for uint32(len(p.objs)) <= i { //nolint:gosec // the table holds at most maxObjects entries
		if n := uint32(len(p.objs)); n < i { //nolint:gosec // the table holds at most maxObjects entries
			heap.Push(&p.free, n)
		}
		p.objs = append(p.objs, object{})
	}
	o.used = true
	p.objs[i] = o
}

// freeSlots is a min-heap of table indexes ([container/heap]).
type freeSlots []uint32

func (h freeSlots) Len() int           { return len(h) }
func (h freeSlots) Less(i, j int) bool { return h[i] < h[j] }
func (h freeSlots) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *freeSlots) Push(x any)        { *h = append(*h, x.(uint32)) } //nolint:forcetypeassert // heap.Push passes what [player] pushes, a uint32
func (h *freeSlots) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// selectObject selects the table or stock object i into the context.
func (p *player) selectObject(i uint32) {
	p.flushStroke()
	var o object
	if i&0x80000000 != 0 {
		s, ok := stockObjects[i&^0x80000000]
		if !ok {
			return
		}
		o = s
	} else if e := p.object(i); e != nil && e.used {
		o = *e
	} else {
		return
	}
	switch {
	case o.pen != nil:
		p.dc.pen = o.pen
	case o.brush != nil:
		p.dc.brush = o.brush
	case o.font != nil:
		p.dc.font = o.font
	case o.palette != nil:
		p.dc.palette = o.palette
	case o.region != nil:
		p.setClip(o.region, 5)
	}
}

// deleteObject frees the table entry i.
func (p *player) deleteObject(i uint32) {
	if e := p.object(i); e != nil {
		if e.used {
			heap.Push(&p.free, i)
		}
		*e = object{}
	}
}
