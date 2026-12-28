package office

import "github.com/gotenberg/litho/pkg/internal/limits"

// textChargeStep is how many bytes of text past the elements' share an
// XML parse reads between two charges of the memory budget.
const textChargeStep = 64 << 10

// TextCharge charges a conversion's memory budget for the text an XML
// parse keeps, its character data and attribute values, beyond what the
// elements' own charge covers. [limits.XMLElementCost] counts an element
// with its text and attributes, so a part whose strings average that much
// an element costs nothing more; past it, each byte costs one, the bytes of
// a string the tree keeps. A part of few elements holding long strings is
// charged its strings, not its element count. A parser that charges its
// nodes another cost says how much of it stands for their strings
// ([TextCharge.Node]).
//
// A TextCharge counts one parse and is not safe for concurrent use.
type TextCharge struct {
	mem *limits.Budget
	// cost is what the nodes counted are charged, and cover how much of it
	// stands for their strings.
	cost, cover int64
	text        int64
	charged     int64
}

// NewTextCharge returns a TextCharge of one parse charging mem, which may
// be nil.
func NewTextCharge(mem *limits.Budget) *TextCharge {
	return &TextCharge{mem: mem}
}

// Element counts one more element the parse keeps, which the parser charges
// [limits.XMLElementCost] itself.
func (c *TextCharge) Element() { c.Node(limits.XMLElementCost, limits.XMLElementCost) }

// Node counts one more node the parse keeps, which the parser charges cost
// itself, cover of it for the strings of the node.
func (c *TextCharge) Node(cost, cover int64) {
	c.cost += cost
	c.cover += cover
}

// Add counts n more bytes of strings the parse keeps, charging their excess
// over the elements' share once it reaches a step. It fails with the
// budget's refusal.
func (c *TextCharge) Add(n int) error {
	c.text += int64(n)
	if c.over() < textChargeStep {
		return nil
	}
	return c.Settle()
}

// Settle charges whatever excess the counted strings hold over the
// elements' share, at the parse's end. It fails with the budget's refusal.
func (c *TextCharge) Settle() error {
	over := c.over()
	if over <= 0 {
		return nil
	}
	if err := c.mem.ChargeUnits(over, 1, "XML text"); err != nil {
		return err
	}
	c.charged += over
	return nil
}

// Charged returns what the parse's strings were charged.
func (c *TextCharge) Charged() int64 { return c.charged }

// over returns the counted strings' excess over the elements' share and
// what is charged already.
func (c *TextCharge) over() int64 {
	return c.text - c.cover - c.charged
}

// Hold returns what the parse holds of the budget once it has ended, its
// charge charged: the elements' and the strings' charges together.
func (c *TextCharge) Hold(charged int64) TreeHold {
	return TreeHold{mem: c.mem, held: charged, cost: c.cost, cover: c.cover, text: c.text}
}

// TreeHold is what one parsed XML tree holds of a conversion's memory
// budget while its nodes are dropped, part or all of it. The strings of a
// dropped node may live on in the model, which keeps character data and
// attribute values without charging them again, so the hold never falls
// below the bytes of every string the parse made: it keeps the charge of the
// live nodes and what those bytes pass their share by, as a parse of the
// live nodes holding every string would be charged, and never more than the
// parse charged.
//
// A TreeHold is not safe for concurrent use.
type TreeHold struct {
	mem  *limits.Budget
	held int64
	// cost, cover and text are those of the parse ([TextCharge]), of the
	// live nodes but for text.
	cost, cover, text int64
}

// Keep gives back what the hold no longer needs once all its elements but
// n, each counted by [TextCharge.Element], are garbage.
func (h *TreeHold) Keep(n int64) {
	gone := max(h.cost-max(n, 0)*limits.XMLElementCost, 0)
	h.Drop(gone, gone)
}

// Drop gives back what the hold no longer needs once more of its nodes are
// garbage, which [TextCharge.Node] counted cost and cover for in all.
func (h *TreeHold) Drop(cost, cover int64) {
	h.cost, h.cover = max(h.cost-cost, 0), max(h.cover-cover, 0)
	keep := h.cost + max(h.text-h.cover, 0)
	if keep >= h.held {
		return
	}
	h.mem.Release(h.held - keep)
	h.held = keep
}
