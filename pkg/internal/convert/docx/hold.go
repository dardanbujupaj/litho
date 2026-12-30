package docx

import (
	"slices"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// paraNodeCost and runNodeCost are what a paragraph and a run of the
// layout tree cost the conversion's memory budget while the converter
// builds the tree: the nodes each makes, their slots in their parents'
// children, a run's text and what the converter keeps a paragraph beside
// its nodes. A table's cells are charged by the paragraphs and runs they
// hold.
//
// # Corpus evidence
//
//   - probe, docx: the tree of 20,000 empty paragraphs holds 764 bytes of
//     live heap a paragraph; of 20,000 plain runs, twenty a paragraph,
//     630 to 685 bytes a run, a paragraph's share included; of a table of
//     10,000 rows of two cells, each a paragraph of one run, 1,423 bytes
//     a cell, a node's title and alternate text included
//     (TestTreeHold_CoversTheTree).
const (
	paraNodeCost = 832
	runNodeCost  = 672
)

// treeHold is what the tree the converter builds holds of the
// conversion's memory budget, from the document's load until the tree is
// finished and its styles shared ([document.releaseTree]): each paragraph
// ([paraNodeCost]) and run ([runNodeCost]) built and each style the
// document's table adopts ([limits.StyleCost]). The layout charges the
// boxes it makes of the nodes and the styles they hold once it lays the
// tree out, so the hold is given back before the layout starts.
type treeHold struct {
	mem  *limits.Budget
	held int64
}

// holdPart charges the nodes and the styles of a header, a footer or a notice
// built after the document's tree is released, until the function it returns
// is called: before the part is laid out.
func (d *document) holdPart() (release func()) {
	if d.tree != nil {
		return func() {}
	}
	d.tree = &treeHold{mem: d.mem}
	return d.releaseTree
}

// releaseTree gives back what the tree held and stops charging it.
func (d *document) releaseTree() {
	if d.tree == nil {
		return
	}
	d.tree.mem.Release(d.tree.held)
	d.tree = nil
}

// holdShared charges a style the document's table has just adopted,
// recording the refusal.
func (d *document) holdShared() {
	d.chargeTree(limits.StyleCost, "computed styles")
}

// holdNodes charges cost bytes of nodes while the tree is held, recording
// the refusal; it does nothing once the tree is released.
func (d *document) holdNodes(cost int64) {
	if d.tree != nil {
		d.chargeTree(cost, "layout nodes")
	}
}

// chargeTree charges n bytes of the tree, recording the refusal.
func (d *document) chargeTree(n int64, what string) {
	if err := d.tree.mem.Charge(n, what); err != nil {
		d.stop(err)
		return
	}
	d.tree.held += n
}

// take charges count parts of size bytes each that the converter keeps
// until the conversion ends, recording the refusal; it reports whether the
// budget holds them.
func (d *document) take(count int, size int64, what string) bool {
	if err := d.mem.ChargeUnits(int64(count), size, what); err != nil {
		d.stop(err)
		return false
	}
	return true
}

// releaseRoot drops the main part's tree once the layout tree is built
// from it and its sections secs, and gives back what its elements held of
// the memory budget: the body is read once, and the layout and its passes
// read the layout tree. The text the tree holds stays charged, since the
// layout tree keeps strings that share its bytes, and so do the elements
// the document keeps for the headers and footers the layout builds: the
// VML shape types a shape of theirs may name. The tables keyed by element, which the headers and footers read
// too, forget the body's elements.
func (d *document) releaseRoot(secs []*section) {
	root := d.root
	if root == nil {
		return
	}
	var after func()
	if rootReleased != nil {
		after = rootReleased(root)
	}
	d.root = nil
	// The sections' paragraphs, the line numbering and the table of
	// contents read the body alone, and are done with it.
	for _, s := range secs {
		s.blocks = nil
	}
	for i := range d.heightAnchors {
		d.heightAnchors[i].geo.blocks = nil
	}
	d.lineSect, d.lineRead = nil, false
	if d.toc != nil {
		d.toc.sources, d.toc.closed = nil, nil
		for _, f := range d.toc.fields {
			f.s, f.at.noteSect = nil, nil
		}
	}
	d.forgetElements(root)
	seen := map[*ooxml.Element]bool{}
	var kept int64
	var count func(e *ooxml.Element)
	count = func(e *ooxml.Element) {
		if e == nil || seen[e] {
			return
		}
		seen[e] = true
		kept++
		for _, k := range e.Children {
			count(k)
		}
	}
	for _, e := range d.vmlTypeElems {
		count(e)
	}
	d.dropRoot(kept)
	if after != nil {
		after()
	}
}

// forgetElements deletes the elements of the tree under root from the
// tables keyed by element, which would otherwise keep them alive.
func (d *document) forgetElements(root *ooxml.Element) {
	r := d.revisions
	tables := []map[*ooxml.Element]bool{r.marked, r.markEnd, r.markStart, r.moved}
	if keyed := len(d.fits) > 0 || len(d.captions) > 0 || len(d.noteSizes) > 0 || slices.ContainsFunc(tables, func(m map[*ooxml.Element]bool) bool { return len(m) > 0 }); !keyed {
		return
	}
	stack := []*ooxml.Element{root}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		delete(d.fits, e)
		delete(d.captions, e)
		delete(d.noteSizes, e)
		for _, m := range tables {
			delete(m, e)
		}
		stack = append(stack, e.Children...)
	}
}

// rootReleased, when set by a test, is called with the main part's tree
// before [document.releaseRoot] drops it, and what it returns once the
// tree is dropped.
var rootReleased func(root *ooxml.Element) func()
