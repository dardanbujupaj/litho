package svg

import (
	"hash/maphash"
	"reflect"
	"slices"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// recentValues is how many computed values a [Page] keeps for the elements
// that follow, each in the slot its declarations hash to: a chart, a map and
// a page of icons repeat a few styles.
const recentValues = 64

// sharedValues are the values the declarations decls compute under parent on
// an element name.
type sharedValues struct {
	parent *values
	name   string
	decls  []css.SVGDeclaration
	values *values
	// slot is the place in [Page.recent], -1 for none.
	slot int
}

// recentInherited is how many of what the drawings of a document inherit a
// [Page] keeps: the cells of a table's row differ, and its rows repeat.
const recentInherited = 4

// valuesSeed seeds the hashes of [Page.shared].
var valuesSeed = maphash.MakeSeed()

// ofElement reports a declaration that [style] keeps for the element alone,
// outside its values.
func ofElement(dc css.SVGDeclaration) bool {
	switch dc.Property {
	case "transform", "transform-origin", "transform-box", "translate", "rotate", "scale":
		return true
	}
	return dc.Geometry
}

// shared returns the values an element met before computed from the same
// declarations under the same parent, which are those of the element n (CSS
// Cascade 5, 4), as the cascade of HTML elements reuses its styles. Its
// values are nil when none is kept, and its key is then for [Page.share].
func (p *Page) shared(n *html.Node, parent *values, list []css.SVGDeclaration) sharedValues {
	key := sharedValues{parent: parent, name: n.Data, slot: -1}
	if _, ok := langAttr(n); ok {
		return key
	}
	var h maphash.Hash
	h.SetSeed(valuesSeed)
	maphash.WriteComparable(&h, parent)
	h.WriteString(n.Data)
	for _, dc := range list {
		switch {
		case ofElement(dc):
			continue
		case dc.Property == "all" || len(dc.Value) > chargeStep:
			// all reaches what the element keeps for itself, and a
			// long value is charged for each element.
			return key
		}
		h.WriteString(dc.Property)
		h.WriteString(dc.Value)
	}
	key.slot = int(h.Sum64() % recentValues) // fits int: below recentValues
	p.mu.Lock()
	kept := p.recent[key.slot]
	p.mu.Unlock()
	if kept.parent != parent || kept.name != n.Data {
		return key
	}
	i := 0
	for _, dc := range list {
		if ofElement(dc) {
			continue
		}
		if i == len(kept.decls) || kept.decls[i] != dc {
			return key
		}
		i++
	}
	if i == len(kept.decls) {
		key.values = kept.values
	}
	return key
}

// share keeps v, which list computes, under the key [Page.shared] returned.
func (p *Page) share(key sharedValues, v *values, list []css.SVGDeclaration) {
	if key.slot < 0 {
		return
	}
	key.values = v
	key.decls = slices.DeleteFunc(slices.Clone(list), ofElement)
	p.mu.Lock()
	p.recent[key.slot] = key
	p.mu.Unlock()
}

// inherited are the values the svg element of a drawing inherits from those
// around it and from ctx, its style in the document.
type inherited struct {
	around, values *values
	ctx            Context
}

// inheritedBy returns the values the svg element of an HTML document styled
// ctx inherits, around being those of its parent, nil for none. The drawings
// of a page mostly inherit the same, which lets their elements share values.
func (p *Page) inheritedBy(around *values, ctx Context) *values {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.around {
		if in := &p.around[i]; in.values != nil && in.around == around && reflect.DeepEqual(in.ctx, ctx) {
			return in.values
		}
	}
	var v *values
	if around != nil {
		v = around.inherit()
	} else {
		v = initialStyle(Context{}).values
	}
	v.embed(ctx)
	copy(p.around[1:], p.around[:])
	p.around[0] = inherited{around: around, values: v, ctx: ctx}
	return v
}
