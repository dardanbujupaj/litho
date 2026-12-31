package html

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// assignment is one value a named string or a running element takes in
// document order (CSS GCPM 3, 1): its name, the anchor that says where it
// landed, its text or its content, and its lead, how far below the page
// area's top its anchor lands when its element starts the page.
type assignment struct {
	name, id string
	value    string
	node     *layout.Node
	lead     float64
	// paged reports a running element whose generated content reads the
	// page or pages counter.
	paged bool
}

// gcpmState holds the named strings and running elements of a document,
// which the page-margin boxes show, and the values the document's
// counters take along it, which the page-margin boxes read.
type gcpmState struct {
	strings, running []assignment
	// placed are the anchors of the last layout, by ID.
	// stringPages and runningPages say which of strings and running each
	// name assigns on each page of that layout, nil until a box asks.
	placed                    map[string]typeset.Dest
	stringPages, runningPages map[string][]pageAssignments
	ids                       int
	// paged holds the Text nodes of generated content that read the page
	// or pages counter.
	paged map[*layout.Node][]pagedText
	// track names the document counters a page-margin box reads, marks
	// their values along the document, and markAt is where the last
	// lookup of [gcpmState.countersAt] stopped.
	track  []string
	marks  []counterMark
	markAt int
}

// active reports a document with named strings, running elements or
// counter marks, whose anchors the page-margin boxes need.
func (g *gcpmState) active() bool {
	return len(g.strings) > 0 || len(g.running) > 0 || len(g.marks) > 0
}

// pagedText is a counter() or counters() of the page or pages counter that
// generated content wrote into a Text node, at bytes start to end: shown
// in a page-margin box, a running element reads the page's values (CSS
// GCPM 3, 1.2.1; CSS Page 3, 6.1).
type pagedText struct {
	start, end int
	item       css.ContentItem
}

// counterMark holds the values of the tracked counters just before and
// just after the element anchored at id runs its counter properties,
// recorded where they change.
type counterMark struct {
	id            string
	before, after [][]int
}

// gcpmID returns an anchor ID no element of the document carries.
func (b *builder) gcpmID() string {
	for {
		b.gcpm.ids++
		id := fmt.Sprintf("litho-gcpm-%d", b.gcpm.ids)
		if _, taken := b.scan.ids[id]; !taken {
			return id
		}
	}
}

// pageAssignments is what one name assigns on one page of a layout, as
// indexes in the document order of the list that holds them.
type pageAssignments struct {
	page, first, last int
	// latest is the last assignment, in document order, on this page or on
	// one before it.
	latest int
}

// place takes the anchors of a new layout, by ID.
func (g *gcpmState) place(anchors map[string]typeset.Dest) {
	g.placed, g.stringPages, g.runningPages = anchors, nil, nil
}

// byPage returns the assignments of list that landed on a page, by name and
// in page order.
func (g *gcpmState) byPage(list []assignment) map[string][]pageAssignments {
	out := map[string][]pageAssignments{}
	for i, a := range list {
		d, ok := g.placed[a.id]
		if !ok {
			continue
		}
		page := d.Page - 1
		of := out[a.name]
		if n := len(of); n > 0 && of[n-1].page == page {
			of[n-1].last = i
			continue
		}
		out[a.name] = append(of, pageAssignments{page: page, first: i, last: i})
	}
	for name, of := range out {
		// The document order is the page order but for what leaves the flow.
		slices.SortStableFunc(of, func(a, b pageAssignments) int { return cmp.Compare(a.page, b.page) })
		kept := of[:0]
		for _, p := range of {
			if n := len(kept); n > 0 && kept[n-1].page == p.page {
				kept[n-1].last = p.last
			} else {
				kept = append(kept, p)
			}
		}
		latest := 0
		for i := range kept {
			latest = max(latest, kept[i].last)
			kept[i].latest = latest
		}
		out[name] = kept
	}
	return out
}

// record adds the assignment a to list.
func (b *builder) record(list *[]assignment, a assignment) {
	b.hold(entryCost)
	*list = append(*list, a)
}

// runAway takes the element n, built as node and styled st, out of the
// flow as a running element (CSS GCPM 3, 1.2.1): element() shows it in the
// page-margin boxes of the pages from the one where it would have been. It
// returns the empty inline box that keeps its place in the flow, anchored
// to tell its page.
func (b *builder) runAway(n *dom.Node, node *layout.Node, st *css.Style) *layout.Node {
	id := b.gcpmID()
	// The empty inline box that stays has no margin of its own.
	a := assignment{name: st.Running, id: id, node: node, lead: b.lead(n, 0), paged: b.gcpm.pagedIn(node, 0)}
	b.record(&b.gcpm.running, a)
	node.ID = ""
	b.movedTarget(n, id)
	return &layout.Node{Kind: layout.Element, Style: anonInline(st), ID: id}
}

// setStrings records the named strings the element n sets, its node
// node, styled st, whose ::before and ::after nodes are before and after
// (CSS GCPM 3, 2.1.1): the values are built from the counters in scope on
// the element.
func (b *builder) setStrings(n *dom.Node, node *layout.Node, st *css.Style, before, after *layout.Node) {
	if node.ID == "" {
		node.ID = b.gcpmID()
	}
	own := 0.0
	if st.Display != css.Inline && st.Display != css.InlineBlock {
		own = max(resolveDim(st.Margin[css.Top], 0), 0)
	}
	lead := b.lead(n, own)
	for _, ns := range st.StringSet {
		v := b.contentText(n, node, ns.Items, before, after)
		b.record(&b.gcpm.strings, assignment{name: ns.Name, id: node.ID, value: v, lead: lead})
	}
}

// contentText returns the text the content list items of string-set or
// bookmark-label build on the element n, built as node, whose ::before and
// ::after nodes are before and after (CSS GCPM 3, 1.1.1; CSS Generated
// Content 3, 8.2), from the counters in scope on the element.
func (b *builder) contentText(n *dom.Node, node *layout.Node, items []css.ContentItem, before, after *layout.Node) string {
	var sb strings.Builder
	write := func(s string) {
		if b.hold(int64(len(s))) {
			sb.WriteString(s)
		}
	}
	for _, it := range items {
		switch it.Kind {
		case css.ItemString:
			write(it.Text)
		case css.ItemAttr:
			if v, ok := attr(n, it.Text); ok {
				write(v)
			} else {
				write(it.Fallback)
			}
		case css.ItemCounter:
			v := 0
			if in := b.counters.innermost(it.Text); in != nil {
				v = in.value
			}
			write(counterText(b.counterStyles, it.Style, it.StyleName, v))
		case css.ItemCounters:
			for i, v := range b.counters.values(it.Text) {
				if i > 0 {
					write(it.Separator)
				}
				write(counterText(b.counterStyles, it.Style, it.StyleName, v))
			}
		case css.ItemContent:
			// content() collapses white space as white-space: normal
			// lays it out (CSS GCPM 3, 2.1.1.1).
			switch it.Text {
			case "before":
				write(collapse(nodeText(before)))
			case "after":
				write(collapse(nodeText(after)))
			case "first-letter":
				write(firstLetter(collapse(textContent(n))))
			case "marker":
				if node.Marker != nil {
					write(collapse(nodeText(node.Marker)))
				}
			default:
				write(collapse(textContent(n)))
			}
		case css.ItemOpenQuote, css.ItemCloseQuote, css.ItemNoOpenQuote, css.ItemNoCloseQuote,
			css.ItemImage, css.ItemLeader, css.ItemNamedString, css.ItemElement,
			css.ItemTargetCounter, css.ItemTargetCounters, css.ItemTargetText:
		}
	}
	return sb.String()
}

// lead returns how far below the page area's top the box of the element n
// starts when it is the first element on its page, own being its own top
// margin: the top margins, borders and paddings of the ancestors whose
// first in-flow content it is lie above it too. Adjoining top margins
// collapse into the largest, a border or a padding keeps them apart, and
// the root element's margin collapses with none (CSS 2.1, 8.3.1); a forced
// break keeps the margins after it (CSS Fragmentation 3, 5.5).
func (b *builder) lead(n *dom.Node, own float64) float64 {
	total, adjoining := 0.0, own
	c := n
	for depth := 0; depth < maxTreeDepth && c.Parent != nil && b.opens(c); depth++ {
		p := c.Parent
		ps := b.computed.Style(p)
		if ps == nil {
			break
		}
		bp := usedBorder(ps.Border[css.Top]) + max(resolveDim(ps.Padding[css.Top], 0), 0)
		if bp > 0 || p.Parent == nil || p.Parent.Type == dom.DocumentNode {
			total += adjoining + bp
			adjoining = 0
		}
		adjoining = max(adjoining, resolveDim(ps.Margin[css.Top], 0))
		c = p
	}
	return total + adjoining
}

// opens reports whether the element c is the first in-flow content of its
// parent: no text but white space, no in-flow element and no ::before
// box comes before it (CSS 2.1, 9.3).
func (b *builder) opens(c *dom.Node) bool {
	if ps := b.computed.Pseudo(c.Parent, css.PseudoBefore); ps != nil && ps.Display != css.DisplayNone && ps.Content.Kind == css.ContentList {
		return false
	}
	for s := c.PrevSibling; s != nil; s = s.PrevSibling {
		switch s.Type { //nolint:exhaustive // comments and the rest make no box
		case dom.TextNode:
			if strings.TrimSpace(s.Data) != "" {
				return false
			}
		case dom.ElementNode:
			st := b.computed.Style(s)
			if st == nil || st.Display == css.DisplayNone || st.Float != css.FloatNone ||
				st.Position == css.Absolute || st.Position == css.Fixed || st.Running != "" || st.Footnote || st.Note != "" {
				continue
			}
			return false
		}
	}
	return true
}

// recordPaged records that generated content wrote the page counter items
// segs into the Text node n.
func (g *gcpmState) recordPaged(n *layout.Node, segs []pagedText) {
	if g.paged == nil {
		g.paged = map[*layout.Node][]pagedText{}
	}
	g.paged[n] = segs
}

// pagedIn reports whether the subtree of n, at depth, holds a Text node
// that reads the page or pages counter.
func (g *gcpmState) pagedIn(n *layout.Node, depth int) bool {
	if n == nil || len(g.paged) == 0 || depth >= maxTreeDepth {
		return false
	}
	if _, ok := g.paged[n]; ok {
		return true
	}
	if g.pagedIn(n.Marker, depth+1) {
		return true
	}
	for _, k := range n.Children {
		if g.pagedIn(k, depth+1) {
			return true
		}
	}
	return false
}

// atPage returns a copy of the subtree of n, at depth, whose page counter
// items say what text gives them on the page a page-margin box shows it
// on.
func (g *gcpmState) atPage(n *layout.Node, text func(css.ContentItem) string, depth int) *layout.Node {
	if n == nil || depth >= maxTreeDepth {
		return n
	}
	c := *n
	if segs, ok := g.paged[n]; ok {
		var sb strings.Builder
		at := 0
		for _, sg := range segs {
			sb.WriteString(n.Text[at:sg.start])
			sb.WriteString(text(sg.item))
			at = sg.end
		}
		sb.WriteString(n.Text[at:])
		c.Text = sb.String()
	}
	c.Marker = g.atPage(n.Marker, text, depth+1)
	if len(n.Children) > 0 {
		c.Children = make([]*layout.Node, len(n.Children))
		for i, k := range n.Children {
			c.Children[i] = g.atPage(k, text, depth+1)
		}
	}
	return &c
}

// trackedValues returns the values of the counters a page-margin box
// reads, in the order of [gcpmState.track].
func (b *builder) trackedValues() [][]int {
	vals := make([][]int, len(b.gcpm.track))
	for i, name := range b.gcpm.track {
		vals[i] = b.counters.values(name)
	}
	return vals
}

// markCounters records the values before, before the element n styled st
// ran its counter properties, and after it, when the element changed them
// or something since the last mark did: a page-margin box shows them as an
// element at the start of the page would see them (CSS Page 3, 6.1). The
// mark anchors at n; an element whose box gets no anchor where it stands
// in the flow, out of the flow or replaced, is left unmarked, and the next
// element records what changed.
func (b *builder) markCounters(n *dom.Node, st *css.Style, before [][]int) {
	g := &b.gcpm
	if n.Namespace != "" || st.Float != css.FloatNone ||
		st.Position == css.Absolute || st.Position == css.Fixed || st.Running != "" || st.Footnote || st.Note != "" {
		return
	}
	switch n.DataAtom { //nolint:exhaustive // every other element gets its node and its anchor
	case atom.Br, atom.Wbr, atom.Img, atom.Input, atom.Select, atom.Textarea, atom.Object, atom.Canvas:
		return
	}
	after := b.trackedValues()
	var last [][]int
	if k := len(g.marks); k > 0 {
		last = g.marks[k-1].after
	} else {
		last = make([][]int, len(g.track))
	}
	if slices.EqualFunc(before, last, slices.Equal) && slices.EqualFunc(after, before, slices.Equal) {
		return
	}
	// An ID of a shadow tree's element is no anchor ([builder.semantics]).
	inShadow := b.frameOpts.shadows.InShadowTree(n)
	id, ok := b.ids[n]
	if !ok && !inShadow {
		id, _ = attr(n, "id")
	}
	if id == "" {
		if n.DataAtom == atom.A && !inShadow {
			// A named anchor's name is its anchor.
			return
		}
		id = b.gcpmID()
		if b.ids == nil {
			b.ids = map[*dom.Node]string{}
		}
		b.ids[n] = id
	}
	b.hold(entryCost + valuesCost(before) + valuesCost(after))
	g.marks = append(g.marks, counterMark{id: id, before: before, after: after})
}

// valuesCost returns what the counter values vals take.
func valuesCost(vals [][]int) int64 {
	n := int64(0)
	for _, v := range vals {
		n += 24 + 8*int64(len(v))
	}
	return n
}

// countersAt returns the values of the tracked counter of index i at the
// start of page index: those before the first mark on that page or a
// later one, those after the last mark past them. Pages come in
// order, so the scan resumes where the last one stopped.
func (g *gcpmState) countersAt(i, index int) []int {
	if len(g.marks) == 0 {
		return nil
	}
	if g.markAt > 0 {
		if d, ok := g.placed[g.marks[g.markAt-1].id]; ok && d.Page-1 >= index {
			g.markAt = 0
		}
	}
	for ; g.markAt < len(g.marks); g.markAt++ {
		if d, ok := g.placed[g.marks[g.markAt].id]; ok && d.Page-1 >= index {
			return g.marks[g.markAt].before[i]
		}
	}
	return g.marks[len(g.marks)-1].after[i]
}

// nodeText returns the text of the Text nodes under n.
func nodeText(n *layout.Node) string {
	if n == nil {
		return ""
	}
	var sb strings.Builder
	stack := []*layout.Node{n}
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if c.Kind == layout.Text {
			sb.WriteString(c.Text)
		}
		for _, v := range slices.Backward(c.Children) {
			stack = append(stack, v)
		}
	}
	return sb.String()
}

// firstLetter returns the first letter of s as ::first-letter takes it
// (CSS GCPM 3, 2.1.1.1, content(first-letter); see [firstLetterSpan]):
// the punctuation alone when no letter follows it, "" for white space.
// The white space before it, which a ::first-letter box covers when it
// stays, is no part of the string.
func firstLetter(s string) string {
	pre, n, _, _ := firstLetterSpan(s, css.WhiteSpaceNormal)
	if n < 0 {
		return ""
	}
	return strings.TrimLeftFunc(s[pre:n], isFirstLetterSpace)
}

// firstLetterOf returns the first letter of the text of the element n
// ([firstLetter]), kept for the references that read it again.
func (b *builder) firstLetterOf(n *dom.Node) string {
	if s, ok := b.letters[n]; ok {
		return s
	}
	s := firstLetter(collapse(textContent(n)))
	if b.letters == nil {
		b.letters = map[*dom.Node]string{}
	}
	b.letters[n] = strings.Clone(s)
	b.hold(entryCost)
	return s
}

// namedString returns the named string name that a page-margin box shows, as
// [pick] says.
func (g *gcpmState) namedString(name string, p css.PagePick, index int, top float64, initial *assignment) (assignment, bool) {
	if g.stringPages == nil {
		g.stringPages = g.byPage(g.strings)
	}
	return pick(g.strings, g.stringPages[name], g.placed, p, index, top, initial)
}

// runningElement returns the running element name that a page-margin box
// shows, as [pick] says.
func (g *gcpmState) runningElement(name string, p css.PagePick, index int, top float64) (assignment, bool) {
	if g.runningPages == nil {
		g.runningPages = g.byPage(g.running)
	}
	return pick(g.running, g.runningPages[name], g.placed, p, index, top, nil)
}

// pick returns the assignment that a page-margin box of page index shows
// under p (CSS GCPM 3, 1.1.2 for string(), 1.2.2 for element()), of those of
// list that pages gives for one name in page order, and false when nothing
// applies:
//
//   - first: the first assignment on the page, else the entry value, the
//     one in effect at the end of the previous page;
//   - start: the first assignment when its element is the first element on
//     the page, else the entry value;
//   - last: the exit value, the one in effect at the end of the page;
//   - first-except: the empty string on a page that assigns, else the
//     entry value.
//
// top is the page area's top on the page: an element is the first on its
// page when its anchor lands no lower than its lead below it. initial,
// when not nil, is the entry value before the first assignment.
func pick(list []assignment, pages []pageAssignments, placed map[string]typeset.Dest, p css.PagePick, index int, top float64, initial *assignment) (assignment, bool) {
	var entry, first, last assignment
	hasEntry, onPage, firstAtTop := false, false, false
	if initial != nil {
		entry, hasEntry = *initial, true
	}
	at, found := slices.BinarySearchFunc(pages, index, func(a pageAssignments, page int) int { return cmp.Compare(a.page, page) })
	if at > 0 {
		entry, hasEntry = list[pages[at-1].latest], true
	}
	if found {
		onPage = true
		first, last = list[pages[at].first], list[pages[at].last]
		firstAtTop = placed[first.id].Y <= top+first.lead+pageTopSlack
	}
	switch p {
	case css.PickStart:
		if onPage && firstAtTop {
			return first, true
		}
	case css.PickLast:
		if onPage {
			return last, true
		}
	case css.PickFirstExcept:
		if onPage {
			return assignment{}, false
		}
	case css.PickFirst, css.PickAllOnce:
		if onPage {
			return first, true
		}
	}
	return entry, hasEntry
}

// footnoteCounter is the counter that numbers footnotes (CSS GCPM 3,
// 3.5).
const footnoteCounter = "footnote"

// footnote turns the element n, built as node and styled st, into a
// footnote (CSS GCPM 3, 3.2): the ::footnote-call it leaves in the flow,
// which carries its body, the element as footnote-display lays it out with
// its ::footnote-marker first (CSS GCPM 3, 3.3, 3.6 and 3.7). A call
// without content still anchors the body.
func (b *builder) footnote(ctx context.Context, n *dom.Node, node *layout.Node, st *css.Style) *layout.Node {
	bs := *st
	bs.Display = css.Block
	if st.FootnoteDisplay == css.FootnoteInline {
		bs.Display = css.Inline
	}
	node.Style = &bs
	if m := b.pseudo(ctx, n, css.PseudoFootnoteMarker); m != nil {
		node.Children = append([]*layout.Node{m}, node.Children...)
	}
	if node.Role == "" || node.Role == "Span" || node.Role == "P" {
		node.Role = "Note"
	}
	call := b.pseudo(ctx, n, css.PseudoFootnoteCall)
	if call == nil {
		call = &layout.Node{Kind: layout.Element, Style: anonInline(st)}
	} else if call.Style.Display != css.Inline {
		cs := *call.Style
		cs.Display = css.Inline
		call.Style = &cs
	}
	call.Footnote = node
	return call
}

// pageTopSlack is how far below the page area's top an element still
// starts the page, for string(name, start): a hundredth of a point.
const pageTopSlack = 0.01

// noteCounter is the counter that numbers notes.
const noteCounter = "note"

// note turns the element n, built as node and styled st, into a note
// (position: note(), the notes WeasyPrint draws): the ::note-call it
// leaves in the flow carries its body, the element with its ::note-marker
// first and its ::note-callback last, which the layout moves to the note
// area of the page the call lands on. A call without content still
// anchors the body.
func (b *builder) note(ctx context.Context, n *dom.Node, node *layout.Node, st *css.Style) *layout.Node {
	if m := b.pseudo(ctx, n, css.PseudoNoteMarker); m != nil {
		node.Children = append([]*layout.Node{m}, node.Children...)
	}
	if cb := b.pseudo(ctx, n, css.PseudoNoteCallback); cb != nil {
		node.Children = append(node.Children, cb)
	}
	if node.Role == "" || node.Role == "Span" || node.Role == "P" {
		node.Role = "Note"
	}
	call := b.pseudo(ctx, n, css.PseudoNoteCall)
	if call == nil {
		call = &layout.Node{Kind: layout.Element, Style: anonInline(st)}
	} else if call.Style.Display != css.Inline {
		cs := *call.Style
		cs.Display = css.Inline
		call.Style = &cs
	}
	call.Footnote = node
	return call
}
