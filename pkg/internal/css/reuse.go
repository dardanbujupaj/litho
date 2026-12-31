package css

import (
	"hash/maphash"
	"slices"
)

// maxReusedCascades bounds the cascades one Compute call remembers for
// reuse; past it the cascade of a new combination is computed and not
// remembered. Anti-DoS guard, not spec-mandated: an entry holds the
// declarations of one element, a few hundred bytes, and a document's
// elements fall in a few hundred combinations of parent style and
// matching rules, so the bound keeps the memory under a few MiB whatever
// the document.
const maxReusedCascades = 1 << 12

// reuseKey is what decides an element's computed style besides its
// declarations: the computed style of its parent, the root's, the
// element's place among display: contents boxes, the languages its
// font-relative units are measured in, and the custom properties its values
// refer to. hash sums the declarations in cascade order.
type reuseKey struct {
	parent, root *Style
	isRoot       bool
	noContents   bool
	boxParent    Display
	hash         uint64
	// vars is the address of the custom properties the declarations read
	// ([mapAddress]), 0 for a cascade that reads none.
	vars uintptr
	// lang and parentLang are the languages the font units of the
	// element and of its parent are measured in.
	lang, parentLang string
}

// reuseDecl is one declaration of a remembered cascade and the origin
// and importance it competed with.
type reuseDecl struct {
	d    *Declaration
	rank int
}

// reusedCascade is a remembered cascade: its declarations in cascade
// order and the style they computed. It holds the custom properties they read,
// so that no other map takes the address its key names.
type reusedCascade struct {
	decls []reuseDecl
	st    *Style
	vars  map[string][]token
}

// reuseCache remembers the computed styles of the cascades of one
// Compute call. Two elements whose declarations are the same in the same
// order, under parents of the same computed style, compute the same
// style (CSS Cascade 4, 4: the computed value is a function of the
// cascaded value and the parent's computed values), so the second takes
// the first's without computing it again. The rows of a table, the
// paragraphs of a section and the items of a list are such elements.
type reuseCache struct {
	// on is set while Compute walks the tree, whose parent styles are
	// the shared ones it computed.
	on      bool
	seed    maphash.Seed
	byKey   map[reuseKey][]reusedCascade
	entries int
	// customs remembers the custom properties of the elements
	// ([computeState.customVars]), at most [maxReusedCascades], which
	// customEntries counts.
	customs       map[customKey][]reusedCustoms
	customEntries int
	// hits counts the cascades that reused a remembered style.
	hits int
}

// reusable reports whether the cascade of cands, in cascade order, repeats
// ([computeState.repeats]) and depends on nothing but the declarations and the
// key: none of them declares or reads a custom property.
func (cs *computeState) reusable(cands []cand, only *[numProps]bool) bool {
	return cs.repeats(cands, only) && !slices.ContainsFunc(cands, func(c cand) bool { return c.d.isCustom || c.reads() })
}

// repeats reports whether the cascade of cands, in cascade order, computes one
// style for all the elements of the same key and custom properties: Compute
// walks the tree, so the parent's style is one a shared table holds and nobody
// writes. A container query unit (which reads the element's containers), an
// animation (which reads the element's ancestors), a counter style name of a
// shadow tree that defines counter styles (resolved from the tree outwards), a
// var() value that may hold one of these, a presentational hint or a style
// attribute (parsed again for each element, never equal to another's) and a
// restricted set of longhands (::first-line) keep it out. A value that turns
// out to read the element once it is substituted, as attr() does, keeps its
// style from being remembered ([computeState.perNode]).
func (cs *computeState) repeats(cands []cand, only *[numProps]bool) bool {
	if !cs.reuse.on || cs.styles == nil || only != nil || cs.containerUnits {
		return false
	}
	for i := range cands {
		c := &cands[i]
		if c.attached() || c.d.containerUnits {
			return false
		}
		scoped := c.scope != nil && len(cs.r.counterScopes.names) > 0
		if c.reads() && (scoped || setsAnimation(c.d.Property)) {
			return false
		}
		for _, e := range c.d.entries {
			if e.id == pAnimationName || scoped && (e.id == pListStyleType || e.id == pContent) {
				return false
			}
		}
	}
	return true
}

// attached reports a declaration read again for each element: a
// presentational hint, or one of a style attribute.
func (c *cand) attached() bool { return c.ord < 0 || c.spec == styleAttrSpec }

// reads reports a declaration whose value refers to the custom properties of
// the element, or to the element itself.
func (c *cand) reads() bool { return len(c.d.pending) > 0 && !c.d.foreign }

// setsAnimation reports a property that sets animation-name.
func setsAnimation(name string) bool { return slices.Contains(longhandsOf(name), pAnimationName) }

// reuseKeyOf returns the key of the cascade of cands under parent, vars being
// the custom properties it reads, nil for none.
func (cs *computeState) reuseKeyOf(cands []cand, parent *Style, isRoot bool, vars map[string][]token) reuseKey {
	c := &cs.reuse
	if c.byKey == nil {
		c.byKey = map[reuseKey][]reusedCascade{}
	}
	h := c.newHash()
	for _, x := range cands {
		maphash.WriteComparable(&h, x.d)
		maphash.WriteComparable(&h, x.rank)
	}
	return reuseKey{parent: parent, root: cs.root, isRoot: isRoot, noContents: cs.noContents, boxParent: cs.boxParent, hash: h.Sum64(), vars: mapAddress(vars), lang: cs.lang, parentLang: cs.parentLang}
}

// newHash returns a hash of the seed of c.
func (c *reuseCache) newHash() maphash.Hash {
	if c.seed == (maphash.Seed{}) {
		c.seed = maphash.MakeSeed()
	}
	var h maphash.Hash
	h.SetSeed(c.seed)
	return h
}

// reused returns the style a remembered cascade of cands under k
// computed, nil for none.
func (cs *computeState) reused(k reuseKey, cands []cand) *Style {
	for _, r := range cs.reuse.byKey[k] {
		if sameDecls(r.decls, cands) {
			cs.reuse.hits++
			return r.st
		}
	}
	return nil
}

// remember keeps st as the style the cascade of cands under k computes with
// the custom properties vars, while fewer than [maxReusedCascades] are kept.
func (cs *computeState) remember(k reuseKey, cands []cand, vars map[string][]token, st *Style) {
	c := &cs.reuse
	if c.entries >= maxReusedCascades {
		return
	}
	decls := make([]reuseDecl, len(cands))
	for i, x := range cands {
		decls[i] = reuseDecl{d: x.d, rank: x.rank}
	}
	c.byKey[k] = append(c.byKey[k], reusedCascade{decls: decls, st: st, vars: vars})
	c.entries++
}

// sameDecls reports whether decls and cands hold the same declarations
// with the same ranks in the same order.
func sameDecls(decls []reuseDecl, cands []cand) bool {
	if len(decls) != len(cands) {
		return false
	}
	for i, x := range cands {
		if decls[i].d != x.d || decls[i].rank != x.rank {
			return false
		}
	}
	return true
}

// customKey is what decides the custom properties of an element: the address of
// its parent's, and its own declarations of them, which hash sums.
type customKey struct {
	parent uintptr
	hash   uint64
}

// reusedCustoms is what the declarations decls make of the custom properties
// parent. It holds parent, whose address its key names.
type reusedCustoms struct {
	decls  []*Declaration
	parent map[string][]token
	made   elementVars
}

// elementVars is the custom properties of an element or a pseudo-element.
type elementVars struct {
	// vars holds them, over base, what the element takes undeclared
	// ([computeState.registeredBase]).
	vars, base map[string][]token
	// lengths names the declared ones [computeState.absolutize] computes.
	lengths []string
	// shared reports vars other elements have too: their parent's, or
	// remembered ones. lengths is then empty.
	shared bool
}

// customVars returns the custom properties of the element whose declarations
// are cands, in cascade order, under those of its parent. A sheet that
// declares custom properties on every element, as utility-class frameworks do,
// makes few maps of them: the elements of the same declarations under one map
// share theirs.
func (cs *computeState) customVars(cands []cand, parent map[string][]token) elementVars {
	decls, attached := cs.customs[:0], false
	for i := range cands {
		if c := &cands[i]; c.d.isCustom {
			decls = append(decls, c.d)
			attached = attached || c.attached()
		}
	}
	cs.customs = decls
	if len(decls) == 0 && len(cs.r.registered) == 0 {
		return elementVars{vars: parent, base: parent, shared: true}
	}
	c := &cs.reuse
	keep := c.on && !attached
	var key customKey
	if keep {
		h := c.newHash()
		for _, d := range decls {
			maphash.WriteComparable(&h, d)
		}
		key = customKey{parent: mapAddress(parent), hash: h.Sum64()}
		for i := range c.customs[key] {
			if r := &c.customs[key][i]; slices.Equal(r.decls, decls) {
				return r.made
			}
		}
	}
	v := elementVars{base: cs.registeredBase(parent)}
	v.vars = v.base
	cs.ofNode = false
	if len(decls) > 0 {
		declared := make(map[string][]token, len(decls))
		names := make([]string, 0, len(decls))
		for _, d := range decls {
			if _, seen := declared[d.Property]; !seen {
				names = append(names, d.Property)
				if reg := cs.r.registered[d.Property]; reg != nil && reg.takesLength() {
					v.lengths = append(v.lengths, d.Property)
				}
			}
			declared[d.Property] = d.custom
		}
		v.vars = cs.resolveCustom(names, declared, v.base, parent)
	}
	v.shared = sameMap(v.vars, parent)
	if keep && !cs.ofNode && len(v.lengths) == 0 && !cs.m.over && c.customEntries < maxReusedCascades {
		v.shared = true
		if c.customs == nil {
			c.customs = map[customKey][]reusedCustoms{}
		}
		c.customs[key] = append(c.customs[key], reusedCustoms{decls: slices.Clone(decls), parent: parent, made: v})
		c.customEntries++
		// The budget holds them as long as the styles.
		cs.varBytes = 0
	}
	return v
}
