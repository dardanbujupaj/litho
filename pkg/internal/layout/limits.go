package layout

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// boxCost is what one generated box costs the conversion's memory budget:
// the box, 640 bytes on a 64-bit platform, and what the layout builds
// around it, its inline formatting state. The style it holds is charged
// apart, once whatever the number of boxes holding it
// ([limits.StyleCost]), and so are its shaped text ([limits.ParaRuneCost]), its
// line boxes ([lineCost]), their glyph runs ([limits.TextCost]) and what
// it paints ([ditemCost]). A layout
// pass holds its boxes until the next pass or the end of the layout, which
// then release them; the white space boxes the table fix-up drops are
// given back as it drops them ([engine.dropBoxes]).
//
// # Corpus evidence
//
//   - probe, html: after block flow, 10,000 empty blocks hold 714 bytes
//     of live heap a box, 20,000 paragraphs of a word and their text
//     boxes 1,609, 22,500 bordered table cells, rows and text boxes 2,017
//     with 150 of it charged apart (TestBoxCostCoversABox).
//   - probe, html: 104,000 boxes of a 174-page table hold 2.2 KB of live
//     heap a box at the end of block flow, their glyphs and shaped text
//     included.
const boxCost = 2 << 10

// lineCost is what one line box a layout keeps costs the conversion's
// memory budget: the [lineBox], 280 bytes on a 64-bit platform in an
// allocation of 288; each of its items adds [lineItemCost] and each of its
// inline box fragments [lineFragCost]. Its glyph runs are charged apart
// ([limits.TextCost]). A line of one short word holds more in its line box
// than in its text; the lines live as long as the layout.
//
// # Corpus evidence
//
//   - probe, html: 461,000 one-word lines of a column 3pt wide hold
//     126.5 MB of line boxes, 288 bytes a line, and 61 MB of items, 144
//     bytes an item, at the end of block flow.
const lineCost = 288

// lineItemCost is one item of a line box, a [lineItem] of 144 bytes, and
// its slot in the line's items.
const lineItemCost = 152

// lineFragCost is one inline box fragment of a line box, an [inlineFrag]
// of 56 bytes in an allocation of 64, and its slot in the line's
// fragments.
const lineFragCost = 72

// lineHeld returns what the line box l costs the conversion's budget.
func lineHeld(l *lineBox) int64 {
	return lineCost + int64(len(l.items))*lineItemCost + int64(len(l.frags))*lineFragCost
}

// linesPerBox is how many line boxes of a block container [boxCost]
// covers for each box of its inline formatting context, the container
// included: the 2 KiB a box is charged hold a line box of a few runs
// beside the box itself, so a paragraph of a line or two costs its
// boxes alone.
const linesPerBox = 1

// chargeLine charges the line box l, which the layout keeps, past the
// line boxes the boxes of its formatting context cover ([linesPerBox]):
// a long paragraph of short lines holds far more in its line boxes than
// in its boxes. The glyph runs of its items are charged in every case
// ([limits.TextCost]): the text stack leaves them to the layout
// ([limits.WithLayoutRuns]).
func (s *inlineState) chargeLine(l *lineBox) {
	var runs, glyphs int64
	for _, it := range l.items {
		if it.text != nil && len(it.text.Glyphs) > 0 {
			runs++
			glyphs += int64(len(it.text.Glyphs))
		}
	}
	charge := func(n int64, what string) {
		if n <= 0 {
			return
		}
		s.e.charge(n, what)
		if s.e.err == nil {
			s.root.ifc.lineCharge += n
		}
	}
	charge(limits.TextCost(runs, glyphs), "glyph runs")
	if len(s.lines) > linesPerBox*(len(s.d.boxes)+1) {
		charge(lineHeld(l), "line boxes")
	}
}

// clearLines drops the lines a layout of b left, which another replaces, and
// gives back what they were charged.
func (e *engine) clearLines(b *box) {
	b.lines = nil
	if d := b.ifc; d != nil {
		e.mem.Release(d.lineCharge)
		e.held -= d.lineCharge
		d.lineCharge = 0
	}
}

// paraCost is what one paragraph of an inline formatting context costs the
// conversion's memory budget past those its boxes cover ([linesPerBox]), one
// for each forced break: its [ifcPara] of 336 bytes, a run of 288 and its
// [runInfo], which live as long as the layout. shapedParaCost is what its
// shaped text holds beside its characters ([limits.ParaRuneCost]), its
// [text.Paragraph] of 328 bytes, the small allocations of its slices and its
// position indexes, which are released with it.
//
// # Corpus evidence
//
//   - probe, html: 10,000 lines of one letter in a pre-wrap block hold 2,387
//     bytes of live heap a line at the end of block flow, 1,394 of them
//     beside its characters, line box and glyphs (TestBoxCostCoversABox).
const (
	paraCost       = 704
	shapedParaCost = 768
)

// maxTreeDepth bounds the nesting of the boxes the engine generates: a node
// deeper than this fails the layout. It is [limits.MaxWalkDepth], which says
// why no converted document reaches it.
const maxTreeDepth = limits.MaxWalkDepth

// errTreeDepth reports boxes nested past [maxTreeDepth].
var errTreeDepth = fmt.Errorf("%w: boxes nested deeper than %d", limits.ErrInputTooLarge, maxTreeDepth)

// ctxCheckEvery is how many boxes the engine generates or lays out
// between two checks of its context, beside the check at every new page:
// a document of many boxes on one page reaches no new page.
const ctxCheckEvery = 1024

// maxStructDepth bounds the depth of the structure tree: a role deeper than
// this does not start an element, its fragments hang from the deepest one.
// It stays below the typeset model's own bound of 256 levels. Anti-DoS
// guard, not spec-mandated: a tagged document nests a dozen roles.
const maxStructDepth = 200

// maxFloats bounds the floats of one block formatting context that lie
// beside each other: a float past it is laid out where it stands, without
// excluding the content beside it, with a warning. Anti-DoS guard, not
// spec-mandated: each line box scans the floats beside it, and a page as
// wide as a page can be ([maxPageSide]) holds a thousand floats 14 points
// wide in a row. The floats that end above a line cost it nothing
// ([bfc.at]), so their number has no bound but the memory budget.
const maxFloats = 1024

// maxRelayouts bounds the extra layout passes of one Layout call: the
// shrink-to-fit fitting of a box beside floats, the second pass of a float
// at its final place, and the passes that honour break-inside: avoid,
// orphans, widows and break-after: avoid. Past it the engine keeps the
// first pass with a warning. Anti-DoS guard, not spec-mandated: nested
// boxes that each avoid breaks would otherwise double the work per level.
const maxRelayouts = 10_000

// freeFitPasses is how many attempts to fit a block formatting context root
// beside floats (CSS 2.1, 9.5) cost nothing of [maxFitWork]: the first ones
// find how narrow its content gets, and few boxes take more.
const freeFitPasses = 16

// maxFitWork bounds the boxes and paragraphs ([engine.ticks]) that the
// attempts past [freeFitPasses] lay out again in one Layout call: 250,000,
// a second or two. Past it a box goes below all the floats beside it with a
// warning. Anti-DoS guard, not spec-mandated: each attempt goes past a float
// and lays the content out again, so many floats beside a large box would
// cost their product.
const maxFitWork = 250_000

// maxFragmentationPasses bounds the passes one inline formatting context
// takes to honour orphans and widows. Anti-DoS guard, not spec-mandated:
// each pass fixes the page breaks the previous one found, and two settle
// every real paragraph.
const maxFragmentationPasses = 4

// maxBackgroundTiles bounds the tiles of a border image and of a
// background drawn one by one: past it a border image is cut short with a
// warning and a gradient, whose tiles are then a fraction of a pixel
// each, draws as its average colour. A repeated background image draws as
// one tiling pattern whatever its count ([engine.patternTiles]).
// Anti-DoS guard, not spec-mandated: a page-sized box tiled with a 4 by 4
// point image takes some 6000 tiles.
const maxBackgroundTiles = 10_000

// maxGroupDepth bounds the groups, for opacity and clipping, nested on a
// page: deeper ones paint their content without the group, with a warning.
// It is [limits.MaxSourceGroupDepth], which says why.
const maxGroupDepth = limits.MaxSourceGroupDepth

// maxLength bounds every length the engine reads from a style, in points:
// a longer one acts as this one. Overflow guard, not spec-mandated: sums of
// such lengths stay far from overflow, and 2^20 points, 370 metres, is
// beyond any page.
const maxLength = 1 << 20

// maxFontSize bounds the font size the engine lays text out at, in
// points: a larger one is laid out at this one, with a warning. Overflow
// guard, not spec-mandated: the text stack scales glyph outlines and
// advances by the size, and 1000 points, 35 centimetres, is taller than a
// letter page.
const maxFontSize = 1000

// maxSpacing bounds letter-spacing and word-spacing, in points, either
// way: a longer one acts as this one. Overflow guard, not spec-mandated:
// it is added once a character, and 1000 points is wider than any page.
const maxSpacing = 1000

// maxFontStretch bounds font-stretch, in percent of the normal width: a
// wider one acts as this one. Overflow guard, not spec-mandated: CSS Fonts
// 4, 2.3 sets no maximum, and the widest OpenType width class is twice
// the normal width.
const maxFontStretch = 1000

// maxSpan bounds the columns and the rows one cell or column asks to span: a
// larger span counts as this one. It is the bound of the HTML Standard, 4.9.11
// (65,534 rows; 1,000 columns, which the readers of HTML clamp to), and the
// table's own rows and columns are bounded by the memory budget alone.
const maxSpan = 65_534

// tableSlotCost is what one slot of a table's grid, a row times a column,
// costs the conversion's memory budget: the index of its cell as the cells are
// placed and as the grid holds it. collapsedSlotCost is what a table of
// collapsed borders holds beside it, the two borders of the slot, a [cborder]
// of 56 bytes each. tableColCost is one column: its [tableCol], its measures
// and its place.
const (
	tableSlotCost     = 8
	tableColCost      = 256
	collapsedSlotCost = 2 * 56
)
