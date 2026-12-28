package svg

import (
	"bytes"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// elementCost is what one element of a parsed drawing costs the
// conversion's memory budget for as long as its [Document] lives: its node
// of the parsed tree, 112 bytes on a 64-bit platform, its slots in the
// document's indexes, its parsed declarations and its computed style once
// drawn. What a drawing's rendering holds is charged apart, by the page
// that holds it.
//
// # Corpus evidence
//
//   - probe, svg: 20,000 elements of each kind, parsed and drawn once at
//     the default size, hold 177 bytes of live heap an empty g, 577 a rect
//     of five attributes and 988 a circle of a style attribute, rendering
//     included (TestTreeCostCoversTheTree).
const elementCost = 384

// attrCost is what one attribute of a parsed drawing costs the
// conversion's memory budget: its three strings' headers, 48 bytes, twice
// over for the room a growing slice leaves, and the tokenizer's span of
// it while its element is read. Its name and value are charged by the
// byte.
//
// # Corpus evidence
//
//   - probe, svg: one element of 400,000 attributes peaks at 238 bytes of
//     live heap an attribute while it is parsed, the slices of its
//     attributes growing.
const attrCost = 128

// textNodeCost is what one text or comment node of a parsed drawing costs
// the conversion's memory budget: its node. Its characters are charged by
// the byte.
const textNodeCost = 128

// treeCost returns what the tree the HTML parser builds of the SVG text
// data holds ([elementCost], [attrCost], [textNodeCost] and the bytes of
// its text and attributes), read with the parser's tokenizer, which
// holds no token: the charge comes before the tree is built.
func treeCost(data []byte) int64 {
	z := html.NewTokenizer(bytes.NewReader(data))
	var cost int64
	for {
		switch z.Next() {
		case html.ErrorToken:
			return cost
		case html.StartTagToken, html.SelfClosingTagToken:
			cost += elementCost
			for more := true; more; {
				var k, v []byte
				k, v, more = z.TagAttr()
				if k == nil && !more {
					break
				}
				cost += attrCost + int64(len(k)+len(v))
			}
		case html.TextToken, html.CommentToken:
			cost += textNodeCost + int64(len(z.Raw()))
		case html.EndTagToken, html.DoctypeToken:
		}
	}
}

// What the rest of a drawing costs the conversion's memory budget, in
// bytes on a 64-bit platform with the room growing slices leave.
const (
	// styleCost is one computed style a [Document] keeps, and its map entry.
	styleCost = 800
	// declarationCost is one declaration of an element's cascade or of a
	// rule, two strings and a flag.
	declarationCost = 56
	// ruleCost is one rule of a style sheet, its selector's compounds and
	// its declarations aside.
	ruleCost = 512
	// compoundCost is what a byte of a selector costs at most: a compound
	// takes two, "a ".
	compoundCost = 64
	// blockCost is what a byte of a declaration block costs at most: a
	// declaration takes four, "a:b;".
	blockCost = 24
	// lengthCost is what a byte of a list of lengths costs at most: a length
	// takes two, "1 ".
	lengthCost = 16
	// pointsCost is what a byte of the points of a polyline costs at most:
	// a point takes four, "1 1 ", its two numbers and its path operator.
	pointsCost = 24
	// textCharCost is one character of a text element while its text is
	// laid out.
	textCharCost = 128
	// pathGlyphCost is one glyph set along a path, a run of its own.
	pathGlyphCost = 384
	// segmentCost is one straight segment of a path a text is set along.
	segmentCost = 96
	// markedCost is one operator of a path that carries markers: its
	// segment, its directions and its vertex.
	markedCost = 200
	// gradientCost is one gradient a rendering keeps, its attributes and map
	// entry, and gradientStopCost one of its stop elements with its color.
	gradientCost     = 1024
	gradientStopCost = 64
	// regionCost is one link region, its strings aside.
	regionCost = 96
	// clipRegionCost is one region of a clip path, its paths aside.
	clipRegionCost = 48
	// stepCost is what a rendering is charged, until it ends, for each
	// element it visits. Nothing holds as much: it bounds the time uses of
	// uses take, which grows as a power of the source's length, where the
	// elements draw nothing that is charged. The default budget allows 16
	// million elements, seconds of drawing.
	stepCost = 64
)

// chargeStep is how many operators, bytes or segments a rendering makes
// before it charges them on its own account: what holds fewer is charged as
// it is drawn.
const chargeStep = 4096

// svgName is what a refusal calls the memory of a drawing.
const svgName = "an SVG drawing"

// hold charges n bytes the document keeps: a refusal ends the conversion.
func (d *Document) hold(n int64) { d.mem.Take(1, n, svgName) }

// hold charges count units of cost bytes that the drawing keeps, and
// reports whether drawing goes on.
func (r *renderer) hold(count int, cost int64) bool {
	if r.full {
		return false
	}
	if err := r.d.mem.ChargeUnits(int64(count), cost, svgName); err != nil {
		r.err, r.full = err, true
		return false
	}
	return true
}

// pass charges count units of cost bytes that the rendering holds until it
// ends ([renderer.end]), and reports whether drawing goes on: the context's
// end stops it too.
func (r *renderer) pass(count int, cost int64) bool {
	if !r.hold(count, cost) {
		return false
	}
	r.passing += int64(count) * cost
	r.full = r.ctx.Err() != nil
	return !r.full
}

// tick counts n operations that nothing charges, and reports whether
// drawing goes on: it looks at the context every [chargeStep] of them.
func (r *renderer) tick(n int) bool {
	if r.ticks += n; r.ticks >= chargeStep {
		r.ticks = 0
		r.full = r.full || r.ctx.Err() != nil
	}
	return !r.full
}

// end gives back what the rendering held for its own time.
func (r *renderer) end() {
	r.d.mem.Release(r.passing)
	r.passing = 0
}

// fail ends the drawing and the conversion with err.
func (r *renderer) fail(err error) {
	r.err, r.full = r.d.mem.Refuse(err), true
}

// enter goes one element deeper, and reports whether
// [models.Limits.MaxConvertDepth] allows it: past it the conversion ends.
// The elements a use, a marker, a mask, a pattern or a clip path draws count
// where they are drawn. The caller calls leave when it returns.
func (r *renderer) enter() bool {
	if limit := r.d.mem.Limits().MaxConvertDepth; r.depth >= limit {
		r.fail(limits.TooDeep(limit))
		return false
	}
	r.depth++
	return true
}

func (r *renderer) leave() { r.depth-- }

// groupHeld returns what a group clipped to clip holds, its content aside.
func groupHeld(clip *typeset.Path) int64 {
	return typeset.FragmentCost(&typeset.Group{Clip: clip})
}
