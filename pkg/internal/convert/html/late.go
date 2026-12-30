package html

import (
	"context"
	"errors"
	"slices"
	"strings"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Late collects what the margins of the pages of a document show, which the
// parts of a document ([ConvertPart]) leave to draw until the page count of
// the whole is known. The pages hold it as [typeset.Late].
type Late struct {
	parts []latePart
}

// latePart is one part laid out: what draws its margins, and its pages.
type latePart struct {
	p     *prepared
	pages []latePage
}

type latePage struct {
	info layout.PageInfo
	into *typeset.Late
}

// What [Late] keeps costs the conversion's memory budget, until the document
// is written: a part, a page and its place in the file, the style of a
// page-margin box or of an element of a band, and an entry of one of the maps
// the margins read.
//
// # Corpus evidence
//
//   - probe, html: 300 parts of one page under a band of three elements hold
//     71,217 bytes of live heap a part, 5.3 KB of them a style; three parts of
//     1,000 pages, 244 bytes a page (TestLateCostsCoverWhatIsKept).
const (
	latePartCost  = 32 << 10
	latePageCost  = 2 << 10
	lateStyleCost = 5 << 10
	lateEntryCost = 192
)

// lateCost returns what p costs once [Late.add] has cut it to what draws its
// margins.
func (p *prepared) lateCost(pages int) int64 {
	cost := latePartCost + int64(pages)*latePageCost
	for _, e := range p.pages.cache {
		cost += lateEntryCost + int64(len(e.style.MarginBoxes))*lateStyleCost
	}
	if p.b == nil {
		return cost
	}
	for _, s := range p.bands {
		cost += nodesCost(s.node, lateStyleCost)
	}
	g := &p.b.gcpm
	cost += int64(len(g.placed)+len(g.strings)+len(g.running)+len(g.marks)) * lateEntryCost
	for _, s := range g.strings {
		cost += int64(len(s.value))
	}
	for _, r := range g.running {
		cost += nodesCost(r.node, 0)
	}
	for _, m := range []map[*dom.Node]string{p.b.texts, p.b.letters} {
		for _, s := range m {
			cost += lateEntryCost + int64(len(s))
		}
	}
	if p.b.targets.byID != nil {
		tree, text := treeCost(p.b.scan.root)
		cost += tree + text + int64(len(p.b.targets.byID)+len(p.b.targets.anchors))*lateEntryCost
	}
	return cost
}

// nodesCost returns what the boxes under n cost, style for the style of each
// element among them.
func nodesCost(n *layout.Node, style int64) int64 {
	cost := int64(0)
	stack := []*layout.Node{n}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		cost += elementCost + int64(len(n.Text))
		if n.Kind != layout.Text {
			cost += style
		}
		stack = append(stack, n.Children...)
	}
	return cost
}

// readsTargets reports a band or a page-margin box with a cross-reference.
func (p *prepared) readsTargets() bool {
	if slices.ContainsFunc(p.bands, func(s *bandState) bool { return s.use.Any }) {
		return true
	}
	for _, e := range p.pages.cache {
		for _, st := range e.style.MarginBoxes {
			if slices.ContainsFunc(st.Content.Items, func(it css.ContentItem) bool {
				return it.Kind == css.ItemTargetText || it.Kind == css.ItemTargetCounter || it.Kind == css.ItemTargetCounters
			}) {
				return true
			}
		}
	}
	return false
}

// CanCountLate reports whether the bands and the user style sheets of a
// document that [Options.CountsPages] can be drawn once its pages are laid out
// and written: not when the page count decides the room of the content, nor
// when a band has a link, which the page lists.
func (o Options) CanCountLate() bool {
	if o.RequiredResources || slices.ContainsFunc(o.Bands, func(b Band) bool {
		return b.Room == RoomContent || strings.Contains(strings.ToLower(b.HTML), "<a")
	}) {
		return false
	}
	return !slices.ContainsFunc(o.UserStylesheets, func(s string) bool {
		s = strings.ToLower(s)
		return strings.Contains(s, "element(") || strings.Contains(s, "@import") || strings.Contains(s, `\`)
	})
}

// lateShare is the part of the conversion's memory budget the headers and the
// footers to draw may take: an eighth, which leaves the budget to the pages. A
// document past it is laid out twice.
const lateShare = 8

// LateFits reports whether the memory budget of ctx has room for what [Late]
// keeps of parts parts. A band counts an element, and the style of its
// ::before, for each "<" of its source.
func (o Options) LateFits(ctx context.Context, parts int) bool {
	part := int64(latePartCost)
	for _, b := range o.Bands {
		part += int64(strings.Count(b.HTML, "<"))*(lateStyleCost+elementCost) + int64(len(b.HTML))
	}
	return part <= limits.BudgetFrom(ctx).Limits().MaxConvertMemoryBytes/lateShare/int64(max(parts, 1))
}

// late returns the late of o's part, nil for none.
func (o Options) late() *Late {
	if o.part == nil {
		return nil
	}
	return o.part.Late
}

// later returns what holds the place of the margins of the page info names,
// nil when they show nothing whatever the page count.
func (p *prepared) later(ctx context.Context, info layout.PageInfo, pages int) []typeset.Fragment {
	if len(p.pages.entry(info).style.MarginBoxes) == 0 && len(p.bands) == 0 {
		return nil
	}
	if p.b != nil && len(p.b.gcpm.running) > 0 {
		// An element the document runs in its margins may hold a link, which
		// the page lists: where it lies with the pages counted so far.
		p.marginContent(ctx, info, pages)
	}
	into := &typeset.Late{}
	p.late = append(p.late, latePage{info: info, into: into})
	return []typeset.Fragment{&typeset.Group{Late: into}}
}

// add keeps of p, whose document is laid out, what draws its margins, and
// charges it.
func (l *Late) add(ctx context.Context, p *prepared) error {
	if len(p.late) == 0 {
		return nil
	}
	part := latePart{p: p, pages: p.late}
	// The layout resolved the page style of every page: the rules, the
	// styles and the trees of the source go.
	values := p.pages.r.FontValues()
	p.pages.r, p.pages.styles = values, nil
	p.late, p.root, p.headings, p.warnings, p.anchors = nil, nil, nil, nil, nil
	of := p.layout
	p.layout = layout.Options{
		Lang: of.Lang, Fallback: of.Fallback, Image: of.Image, PixelFontMetrics: of.PixelFontMetrics,
		BrowserRules: of.BrowserRules, FeatureValues: values.FontFeatureValues, PaletteValues: values.FontPaletteValues,
	}
	if b := p.b; b != nil {
		kept := &builder{
			mem: b.mem, texts: b.texts, letters: b.letters, res: b.res, warned: b.warned, gcpm: b.gcpm, counterStyles: b.counterStyles,
			scan: &scan{lang: b.scan.lang, resourceBase: b.scan.resourceBase, linkBase: b.scan.linkBase, docURL: b.scan.docURL},
		}
		kept.targets.infos = b.targets.infos
		if p.readsTargets() {
			kept.targets, kept.targets.refs, kept.scan.root = b.targets, nil, b.scan.root
		}
		p.b = kept
	}
	mem := limits.BudgetFrom(ctx)
	cost := p.lateCost(len(part.pages))
	if err := mem.Charge(cost, "the headers and the footers to draw"); err != nil {
		return err
	}
	mem.Keep(cost)
	l.parts = append(l.parts, part)
	return nil
}

// Resolve gives the pages collected what draws their margins, in a document of
// total pages. The writer draws them at the end of the document
// ([typeset.Late]), and warn receives the warnings that meets.
func (l *Late) Resolve(total int, warn func(typeset.Warning)) {
	for _, part := range l.parts {
		part.p.o.place.Pages = total
		for i, pg := range part.pages {
			pg.into.Draw = func(ctx context.Context) ([]typeset.Fragment, error) {
				if i == len(part.pages)-1 {
					// The part draws no page after its last.
					defer func() { part.p.pages.styles = nil }()
				}
				return part.p.drawLate(ctx, pg.info, len(part.pages), warn)
			}
		}
	}
	l.parts = nil
}

// drawLate draws the margins of the page info names, of the pages of the
// document. What it charges is given back: the writer keeps none of it.
func (p *prepared) drawLate(ctx context.Context, info layout.PageInfo, pages int, warn func(typeset.Warning)) ([]typeset.Fragment, error) {
	mem := limits.BudgetFrom(ctx)
	before, met := mem.Passing(), len(p.pages.warnings)
	defer func() { mem.Release(mem.Passing() - before) }()
	p.pages.ctx = ctx
	// What a page shows of its margins is cut as the rest of it is
	// ([cullPage]).
	pb := p.setup.layoutBox(p.pageBox(info))
	frags, _ := cullFrags(p.marginContent(ctx, info, pages), typeset.Identity, area{-pb.Bleed, -pb.Bleed, pb.Width + pb.Bleed, pb.Height + pb.Bleed}, 0)
	if err := errors.Join(p.pages.err, ctx.Err()); err != nil {
		return nil, err
	}
	for _, w := range slices.Concat(p.pages.warnings[met:], p.warnings) {
		warn(w)
	}
	p.warnings = nil
	drawn := func(svg *svgState, account *resourceAccount) {
		if svg == nil || account == nil {
			return
		}
		for _, w := range slices.Concat(svg.images.Take(), svg.inline.Take(), account.reduced.take()) {
			warn(w)
		}
	}
	drawn(p.svg, p.res)
	if p.bandRes != nil {
		drawn(&p.bandRes.svg, p.bandRes.resourceAccount)
	}
	return frags, nil
}
