package pdf

import (
	"context"
	"fmt"
	"image"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/page"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
	"github.com/gotenberg/litho/pkg/models"
)

// maxSceneOwnDrawings bounds the drawings [textScene.judgeOwnInk] makes of a
// page beyond its first two, each without a group of the runs whose glyph
// boxes overlap another judged run's wherever their removal changes the
// page, no two runs of a group holding one pixel. Anti-DoS guard, not
// spec-mandated: a crafted page can pile many judged runs on one another,
// each group costing a drawing of the page. Runs set apart share a drawing,
// so a page needs as many as the runs piled on one pixel: a few where a
// heading crosses a large initial or copies of a word lie over one another,
// so 16 leaves room for every real page, and a run past it is left
// unjudged.
const maxSceneOwnDrawings = 16

// sceneOriginSlack is how far apart, in device pixels, the origin the
// renderer shows a glyph at and the one text extraction reads for it may lie
// and still name one glyph. Not spec-mandated: both carry the text position
// through the text rendering matrix and the CTM (ISO 32000-1, 9.4.4), and
// differ by the rounding of that arithmetic alone; at [sceneDPI] a hundredth
// of a pixel is a hundredth of a point, far below the advance of any glyph
// set apart from another.
const sceneOriginSlack = 0.01

// inkVerdict is what [textScene.judgeOwnInk] finds of one run.
type inkVerdict uint8

const (
	// inkUnseen is a run whose removal changes no pixel of its glyph boxes.
	inkUnseen inkVerdict = iota
	// inkSeen is a run whose own ink marks the page.
	inkSeen
	// inkUnjudged is a run the judgement cannot settle: one past
	// [maxSceneOwnDrawings], one with no glyph box, and one none of whose
	// glyphs the renderer shows where text extraction places them.
	inkUnjudged
)

// ownInkOptions is what a caller of [textScene.judgeOwnInk] sets beside the
// runs it judges.
type ownInkOptions struct {
	// omit is the content every drawing leaves out besides the runs judged:
	// none for the page as a viewer shows it, all but text for the runs
	// drawn with nothing else.
	omit models.RenderContent
	// under, when not nil, is told each pixel the own ink of seen run k
	// marks, with the colours, RGB in their three bytes, the page shows there
	// drawn whole, with, and without the run, without: what lies under the
	// run's glyphs, the page's other text included.
	under func(k int, with, without []byte)
	// omitClip leaves the runs judged out of the text clip too
	// ([page.Options.OmitGlyphClip]), so a glyph in a clipping mode, 4 to 7
	// (ISO 32000-1, 9.3.6, Table 106), shows by what its clip lets through
	// as well as by what it paints.
	omitClip bool
}

// glyphPlaces groups the glyphs of a scene by the place they are drawn at:
// glyphs whose origins lie within [sceneOriginSlack] of one another share a
// place, in the order the content shows them. A renderer's glyph is known by
// its origin alone ([page.Options.OmitGlyph]), which names a place, and
// several glyphs may be drawn at one, a symbol built of a dark shape and a
// white sign over it, or a hidden copy of a word under another; the k-th
// glyph the renderer shows at a place is the k-th glyph shown there, since
// both read the content in its order.
//
// # Corpus evidence
//
//   - All corpora: 142,185 places hold a judged glyph among several, 54 of
//     them with a count the renderer and extraction disagree on.
//   - pdfjs bug1146106.pdf: white weather signs over blue squares, at one
//     origin, read white on white; judged on their squares, all 14 pass.
//   - pdfjs issue9186.pdf: zero-width spaces at the origin of the letters
//     after them no longer show by the letters' ink.
//   - govdocs/pdf thread_000_000208.pdf: a heading filled and drawn again in mode
//     7 to clip an image; the fill copy, painted over by the image, shows no
//     ink of its own.
type glyphPlaces struct {
	at      *boxIndex
	of      []int
	members [][]int
}

// places returns the places of every glyph of s, at the geometry s draws at.
func (s *textScene) places() *glyphPlaces {
	origins := make([][4]float64, len(s.elements))
	for i, el := range s.elements {
		p := s.geo.Matrix.Apply(geom.Point{X: el.X, Y: el.Y})
		origins[i] = [4]float64{p.X, p.Y, p.X, p.Y}
	}
	g := &glyphPlaces{at: newBoxIndex(origins), of: make([]int, len(s.elements))}
	var counts []int
	for i, o := range origins {
		c, ok := g.place(geom.Point{X: o[0], Y: o[1]})
		if !ok {
			c = len(counts)
			counts = append(counts, 0)
		}
		g.of[i] = c
		counts[c]++
		g.at.addTo(i + 1)
	}
	// The glyphs of every place share one slice, each place the length of its
	// own.
	g.members = make([][]int, len(counts))
	all := make([]int, len(origins))
	for c, n := range counts {
		g.members[c], all = all[:0:n], all[n:]
	}
	for i, c := range g.of {
		g.members[c] = append(g.members[c], i)
	}
	return g
}

// place returns the place of the glyph a renderer shows at origin p, or
// false when no glyph of the scene lies there.
func (g *glyphPlaces) place(p geom.Point) (int, bool) {
	e, ok := g.at.nearest(p, sceneOriginSlack)
	if !ok {
		return 0, false
	}
	return g.of[e], true
}

// counter returns a [page.Options.OmitGlyph] that leaves every glyph in and
// counts, in drawn, the glyphs the renderer shows at each place.
func (g *glyphPlaces) counter(drawn []int) func(geom.Point) bool {
	return func(p geom.Point) bool {
		if c, ok := g.place(p); ok {
			drawn[c]++
		}
		return false
	}
}

// glyphOmitter leaves out of a drawing the glyphs omit marks, each known by
// its place and its rank there ([glyphPlaces]). drawn counts the glyphs the
// renderer showed at each place in the drawing of the whole page: where it
// is the count of the scene's glyphs there, the k-th glyph shown is the k-th
// the scene holds, and only a glyph omit marks leaves; where the two counts
// differ, a glyph the renderer leaves undrawn (in an optional content group
// that is off, under a font that does not load) or shows that extraction
// does not place, the ranks do not line up, and every glyph shown at a place
// holding a marked glyph leaves. hits, when not nil, marks each glyph the
// drawing left out.
type glyphOmitter struct {
	places *glyphPlaces
	drawn  []int
	omit   []bool
	shown  []int
	hits   []bool
	// marked holds, for each place whose counts differ that a glyph was shown
	// at, whether it holds a marked glyph.
	marked map[int]bool
}

// newGlyphOmitter returns the omitter that leaves out the glyphs idx names.
func newGlyphOmitter(places *glyphPlaces, drawn []int, idx []int, hits []bool) *glyphOmitter {
	o := &glyphOmitter{places: places, drawn: drawn, omit: make([]bool, len(places.of)), shown: make([]int, len(drawn)), hits: hits}
	for _, i := range idx {
		o.omit[i] = true
	}
	return o
}

// omitGlyph is the [page.Options.OmitGlyph] of the drawing. The renderer
// calls it on one goroutine of its own, in content order.
func (o *glyphOmitter) omitGlyph(p geom.Point) bool {
	c, ok := o.places.place(p)
	if !ok {
		return false
	}
	k := o.shown[c]
	o.shown[c]++
	members := o.places.members[c]
	if o.drawn[c] == len(members) && k < len(members) {
		i := members[k]
		if o.omit[i] && o.hits != nil {
			o.hits[i] = true
		}
		return o.omit[i]
	}
	// Every glyph shown there is answered alike, so the glyphs of the place are
	// read once.
	found, known := o.marked[c]
	if known {
		return found
	}
	for _, i := range members {
		if o.omit[i] {
			found = true
			if o.hits != nil {
				o.hits[i] = true
			}
		}
	}
	if o.marked == nil {
		o.marked = make(map[int]bool)
	}
	o.marked[c] = found
	return found
}

// misranked reports, once the drawing is done, that glyph i lies at a place
// holding several glyphs whose ranks the drawing did not keep: the renderer
// showed a different count of glyphs there than in the drawing of the whole
// page, a form XObject a smaller [page.Options.Within] skips holding some of
// them, so what it left out there need not be glyph i's own ink.
func (o *glyphOmitter) misranked(i int) bool {
	c := o.places.of[i]
	n := len(o.places.members[c])
	return n > 1 && o.drawn[c] == n && o.shown[c] != n
}

// glyphDrawing is what the drawings of one [textScene.judgeOwnInk] share: the
// places of the scene's glyphs, the count of glyphs the drawing of the whole
// page showed at each, the decoded resources, and the pixel budget.
type glyphDrawing struct {
	places *glyphPlaces
	drawn  []int
	shared *page.Shared
	budget int64
}

// showsOwnInk reports, parallel to runs, whether each run of pg's glyphs
// shows by its own ink over the page as a viewer shows it
// ([textScene.judgeOwnInk]). A run the judgement cannot settle counts as
// unseen: redaction refuses over it and white text keeps its invisibility,
// the answers that leak and invent nothing.
func (s *textScene) showsOwnInk(ctx context.Context, r *Reader, pg *document.Page, region [4]float64, runs [][]int) ([]bool, error) {
	verdicts, err := s.judgeOwnInk(ctx, r, pg, region, runs, ownInkOptions{})
	if err != nil {
		return nil, err
	}
	seen := make([]bool, len(runs))
	for k, v := range verdicts {
		seen[k] = v == inkSeen
	}
	return seen, nil
}

// judgeOwnInk judges, parallel to runs, whether each run of pg's glyphs
// shows by its own ink: whether the page drawn without the run differs from
// the page drawn whole at a pixel inside the run's glyph boxes. A pixel is
// the run's when removing the run changes it, whatever other glyph's box
// also holds it, so a word shows where it marks the page even under the box
// of a larger glyph that leaves it uncovered. A run a later opaque fill, an
// image or other text paints over changes nothing removed, and does not show
// (ISO 32000-1, 8.2: later marks paint over earlier ones); nor does text
// drawn in the colour of what lies under it, white on a white rectangle among
// it.
//
// The page is drawn whole and without every run judged, both at [sceneDPI]
// over the runs' glyph boxes alone ([page.Options.Within]) and both leaving
// out what o omits; a run whose removal changes a pixel no other judged
// run's box holds shows. A run whose changed pixels all lie under another
// judged run's box is drawn without it and the runs that share no pixel
// with it alone, in up to [maxSceneOwnDrawings] such drawings
// ([textScene.groupRuns]); one past the bound, and one none of whose
// glyphs the renderer shows where text extraction places them, is left
// unjudged. A glyph leaves a drawing as itself, by its place and its rank
// there ([glyphPlaces]), so another glyph drawn at its origin, the dark
// shape under a white sign or a visible word over a hidden copy, stays in.
// region frames the drawing as [textScene.frame] frames it. It
// fails when the page cannot be drawn, or when the runs' glyph boxes pass
// [maxSceneCoverWork].
func (s *textScene) judgeOwnInk(ctx context.Context, r *Reader, pg *document.Page, region [4]float64, runs [][]int, o ownInkOptions) ([]inkVerdict, error) {
	verdicts := make([]inkVerdict, len(runs))
	judged := make([]bool, len(s.elements))
	var all []int
	for _, run := range runs {
		for _, i := range run {
			if s.elements[i].InkBox != [4]float64{} && !judged[i] {
				judged[i] = true
				all = append(all, i)
			}
		}
	}
	if len(all) == 0 {
		for k := range verdicts {
			verdicts[k] = inkUnjudged
		}
		return verdicts, nil
	}
	pg, box, err := s.frame(pg, region)
	if err != nil {
		return nil, err
	}
	if err := s.countCover(ctx, func(i int) bool { return judged[i] }); err != nil {
		return nil, err
	}
	budget := limits.WithDefaults(r.doc.Limits()).MaxRenderPixels
	within, err := s.inkMask(all, budget)
	if err != nil {
		return nil, err
	}
	shared := page.NewShared(budget)
	places := s.places()
	drawn := make([]int, len(places.members))
	if s.with, err = s.render(ctx, r, pg, box, page.Options{Omit: o.omit, Within: within, Shared: shared, OmitGlyph: places.counter(drawn)}); err != nil {
		return nil, fmt.Errorf("drawing the page: %w", err)
	}
	if b := s.with.Bounds(); b.Dx() != s.geo.Width || b.Dy() != s.geo.Height {
		return nil, fmt.Errorf("page drawn as %v, its geometry %dx%d", b, s.geo.Width, s.geo.Height)
	}
	// The render calls OmitGlyph on one goroutine of its own and is done
	// with it when it returns, so drawn and hits are read after it alone.
	hits := make([]bool, len(s.elements))
	omitter := newGlyphOmitter(places, drawn, all, hits)
	without, err := s.render(ctx, r, pg, box, page.Options{
		Omit: o.omit, Within: within, Shared: shared, OmitGlyphClip: o.omitClip,
		OmitGlyph: omitter.omitGlyph,
	})
	if err != nil {
		return nil, fmt.Errorf("drawing the page without the judged text: %w", err)
	}
	if without.Bounds() != s.with.Bounds() {
		return nil, fmt.Errorf("drawings of %v and %v", s.with.Bounds(), without.Bounds())
	}
	var pending []int
	for k, run := range runs {
		if !slices.ContainsFunc(run, func(i int) bool { return hits[i] }) || slices.ContainsFunc(run, omitter.misranked) {
			verdicts[k] = inkUnjudged
			continue
		}
		alone, shared2 := s.ownChange(run, without, o.underRun(k))
		switch {
		case alone:
			verdicts[k] = inkSeen
		case shared2:
			pending = append(pending, k)
		}
	}
	groups, left, err := s.groupRuns(ctx, runs, pending)
	if err != nil {
		return nil, err
	}
	for _, k := range left {
		verdicts[k] = inkUnjudged
	}
	for _, group := range groups {
		if err := s.groupDrawing(ctx, r, pg, box, runs, group, o, glyphDrawing{places, drawn, shared, budget}, verdicts); err != nil {
			return nil, err
		}
	}
	return verdicts, nil
}

// maxOwnBoxShare is how many times the pixels of its glyph boxes the box
// holding a run may count for [textScene.ownPixels] to go through that box. Not
// spec-mandated. Two glyphs of a turned line can lie at two corners of the
// page, and a page can show thousands of such runs: past this share the pixels
// of the glyph boxes alone are gone through and put in order, which costs more
// for each of them.
const maxOwnBoxShare = 16

// ownPixels calls visit with each pixel run's glyph boxes hold, at its place in
// the raster read row by row and in that order, and how many of them hold it,
// until visit returns false.
func (s *textScene) ownPixels(run []int, visit func(at int, boxes uint32) bool) {
	var box image.Rectangle
	var area int64
	for _, i := range run {
		r := s.rects[i]
		box = box.Union(r)
		area += int64(r.Dx()) * int64(r.Dy())
	}
	w, size := s.geo.Width, box.Dx()*box.Dy() // fits int: box within the raster; w*h <= MaxRenderPixels, inkMask's NewMask
	if int64(size)/maxOwnBoxShare > area {
		s.ownPlaces(run, visit)
		return
	}
	s.own = slices.Grow(s.own[:0], size)[:size]
	clear(s.own)
	for _, i := range run {
		r := s.rects[i].Sub(box.Min)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			row := s.own[y*box.Dx()+r.Min.X : y*box.Dx()+r.Max.X]
			for x := range row {
				row[x]++
			}
		}
	}
	for y := range box.Dy() {
		at := (box.Min.Y+y)*w + box.Min.X
		for x, n := range s.own[y*box.Dx() : (y+1)*box.Dx()] {
			if n != 0 && !visit(at+x, n) {
				return
			}
		}
	}
}

// ownPlaces is [textScene.ownPixels] for a run whose glyph boxes hold little of
// the box holding them.
func (s *textScene) ownPlaces(run []int, visit func(at int, boxes uint32) bool) {
	var places []int
	for _, i := range run {
		r := s.rects[i]
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				places = append(places, y*s.geo.Width+x)
			}
		}
	}
	slices.Sort(places)
	var boxes uint32
	for k, at := range places {
		boxes++
		if k+1 < len(places) && places[k+1] == at {
			continue
		}
		if boxes != 0 && !visit(at, boxes) {
			return
		}
		boxes = 0
	}
}

// ownChange compares the page drawn whole with without over the pixels of
// run's glyph boxes: alone reports a changed pixel no other glyph box counted
// holds, shared one other boxes hold too. under, when not nil, is told the
// colours the page drawn whole and without show at each changed pixel of the
// first kind, and the comparison then visits them all.
func (s *textScene) ownChange(run []int, without *image.NRGBA, under func(with, without []byte)) (alone, shared bool) {
	s.ownPixels(run, func(at int, boxes uint32) bool {
		a, b := s.with.Pix[4*at:4*at+3:4*at+3], without.Pix[4*at:4*at+3:4*at+3]
		if !inkChanged(a, b) {
			return true
		}
		shared = true
		if s.cover[at] != boxes {
			return true
		}
		alone = true
		if under == nil {
			return false
		}
		under(a, b)
		return true
	})
	return alone, shared
}

// underRun returns [ownInkOptions.under] for run k, nil when o sets none.
func (o ownInkOptions) underRun(k int) func(with, without []byte) {
	if o.under == nil {
		return nil
	}
	return func(with, without []byte) { o.under(k, with, without) }
}

// groupRuns parts the runs pending names into groups no two runs of which
// hold one pixel, each judged by a drawing of its own
// ([textScene.groupDrawing]), at most [maxSceneOwnDrawings] of them; left
// holds the runs that join none.
func (s *textScene) groupRuns(ctx context.Context, runs [][]int, pending []int) (groups [][]int, left []int, err error) {
	if len(pending) == 0 {
		return nil, nil, nil
	}
	// The boxes of the n-th run pending go from starts[n] to starts[n+1]. Two
	// boxes of whole pixels share one when they share area.
	var boxes [][4]float64
	starts := make([]int, 1, len(pending)+1)
	for _, k := range pending {
		for _, i := range runs[k] {
			if r := s.rects[i]; !r.Empty() {
				boxes = append(boxes, [4]float64{float64(r.Min.X), float64(r.Min.Y), float64(r.Max.X), float64(r.Max.Y)})
			}
		}
		starts = append(starts, len(boxes))
	}
	layout := newBoxIndex(boxes)
	var held []*boxIndex // the boxes of each group
	for n, k := range pending {
		if n%100 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		own := boxes[starts[n]:starts[n+1]]
		// A run joins the first group it fits in, so few groups are drawn.
		g := slices.IndexFunc(held, func(x *boxIndex) bool {
			return !slices.ContainsFunc(own, func(box [4]float64) bool {
				return x.any(func(b [4]float64) bool { return boxesMeet(box, b) })
			})
		})
		if g < 0 {
			if g = len(held); g == maxSceneOwnDrawings {
				left = append(left, k)
				continue
			}
			if err := limits.HoldMore(ctx, int64(len(boxes))*boxIndexBytes); err != nil {
				return nil, nil, err
			}
			held, groups = append(held, layout.emptied()), append(groups, nil)
		}
		groups[g] = append(groups[g], k)
		for i := starts[n]; i < starts[n+1]; i++ {
			held[g].add(i)
		}
	}
	return groups, left, nil
}

// groupDrawing draws the page without the runs group names over their glyph
// boxes, as o sets, and marks seen in verdicts each of them the drawing
// differs from the page drawn whole at one of its pixels. No two runs of the
// group hold one pixel, so what differs inside one run's boxes is its own
// ink alone.
func (s *textScene) groupDrawing(ctx context.Context, r *Reader, pg *document.Page, box models.RenderBox, runs [][]int, group []int, o ownInkOptions, d glyphDrawing, verdicts []inkVerdict) error {
	var idx []int
	for _, k := range group {
		idx = append(idx, runs[k]...)
	}
	within, err := s.inkMask(idx, d.budget)
	if err != nil {
		return err
	}
	var inked []int
	for _, i := range idx {
		if s.elements[i].InkBox != [4]float64{} {
			inked = append(inked, i)
		}
	}
	omitter := newGlyphOmitter(d.places, d.drawn, inked, nil)
	without, err := s.render(ctx, r, pg, box, page.Options{
		Omit: o.omit, Within: within, Shared: d.shared, OmitGlyphClip: o.omitClip,
		OmitGlyph: omitter.omitGlyph,
	})
	if err != nil {
		return fmt.Errorf("drawing the page without judged runs: %w", err)
	}
	if without.Bounds() != s.with.Bounds() {
		return fmt.Errorf("drawings of %v and %v", s.with.Bounds(), without.Bounds())
	}
	for _, k := range group {
		if slices.ContainsFunc(runs[k], omitter.misranked) {
			verdicts[k] = inkUnjudged
			continue
		}
		if s.ownDiffers(runs[k], without, o.underRun(k)) {
			verdicts[k] = inkSeen
		}
	}
	return nil
}

// ownDiffers reports whether without differs from the page drawn whole at a
// pixel of run's glyph boxes. under, when not nil, is told the colours the
// page drawn whole and without show at each pixel that differs, and the
// comparison then visits them all.
func (s *textScene) ownDiffers(run []int, without *image.NRGBA, under func(with, without []byte)) bool {
	seen := false
	s.ownPixels(run, func(at int, _ uint32) bool {
		a, b := s.with.Pix[4*at:4*at+3:4*at+3], without.Pix[4*at:4*at+3:4*at+3]
		if !inkChanged(a, b) {
			return true
		}
		seen = true
		if under == nil {
			return false
		}
		under(a, b)
		return true
	})
	return seen
}

// inkMask marks the pixels of the glyph boxes of the glyphs idx names, for
// [page.Options.Within].
func (s *textScene) inkMask(idx []int, budget int64) (*surface.Mask, error) {
	m, err := surface.NewMask(s.geo.Width, s.geo.Height, budget)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", page.ErrTooLarge, err)
	}
	for _, i := range idx {
		r := s.rects[i]
		for y := r.Min.Y; y < r.Max.Y; y++ {
			row := m.A[y*m.Width : (y+1)*m.Width]
			for x := r.Min.X; x < r.Max.X; x++ {
				row[x] = 1
			}
		}
	}
	return m, nil
}
