package css

import (
	"context"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// ForRoot returns r with the var(), attr() and env() values of its @page
// rules substituted, for the document whose root element is root, styled
// under opts: the page context inherits from the root element (CSS Page 3,
// 4.4), and the page-margin boxes from the page context, so their
// descriptors and declarations read the custom properties of the root
// element. It returns r itself when no @page rule holds such a value. In r,
// a descriptor that holds one sets nothing.
//
// A descriptor invalid once substituted takes its initial value (CSS
// Variables 1, 3.1): no margin, no background, the paper's size.
//
// ctx's error stops it, as does its budget refusing the values.
//
// # Corpus evidence
//
//   - probe, html: Chromium 159 gives size, margin, background, width,
//     page-orientation and the declarations of a margin box the custom
//     properties of the root element, those of its style attribute, of a
//     :has() rule and of @property included, and none of the body's. A
//     custom property declared in the @page rule or in the margin box
//     itself changes nothing: a fallback applies beside it, and the root
//     element's value wins over it. An undefined property leaves the page
//     without a margin or a background, over an earlier valid declaration
//     too.
func (r *Resolver) ForRoot(ctx context.Context, root *html.Node, opts ComputeOptions) (*Resolver, error) {
	if !slices.ContainsFunc(r.pages, func(p resolvedPage) bool { return p.rule.pends() }) {
		return r, nil
	}
	cs := &computeState{
		r: r, opts: opts, m: pageMatcher(opts), mem: limits.BudgetFrom(ctx), anc: &ancestorFilter{},
		stamp: make([]int, len(r.rules)), spec: make([]uint32, len(r.rules)), prox: make([]int32, len(r.rules)), elem: 1,
	}
	cs.m.mem, cs.m.ctx = cs.mem, ctx
	var vars map[string][]token
	if root != nil {
		cs.node = root
		cs.lang = cs.unitLang(root)
		cs.rootLang = cs.lang
		_, vars = cs.cascade(cs.elementCands(root, &cs.r.elems), initialStyle, nil, true, nil)
		// The page context is no element: attr() reads nothing on it.
		cs.node, cs.warns = nil, warnings{}
	}
	vars = cs.registeredBase(vars)
	out := *r
	out.pages = slices.Clone(r.pages)
	for i := range out.pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if out.pages[i].rule.pends() {
			out.pages[i].rule = cs.substitutePage(out.pages[i].rule, vars)
		}
	}
	cs.mem.Release(cs.varBytes)
	out.warns = slices.Concat(r.warns, cs.warns.result())
	return &out, ctx.Err()
}

// pageMatcher returns the matcher of a cascade of @page rules under opts.
func pageMatcher(opts ComputeOptions) *matcher {
	return newMatcher(opts.Lang, 0, opts.Mode == Quirks, opts.Shadows)
}

// pends reports an @page rule holding a value [Resolver.ForRoot]
// substitutes.
func (p *pageRule) pends() bool {
	pending := func(d Declaration) bool { return len(d.pending) > 0 }
	return slices.ContainsFunc(p.decls, func(d pageDecl) bool { return d.pending != nil }) ||
		slices.ContainsFunc(p.context, pending) ||
		slices.ContainsFunc(p.margins, func(m marginRule) bool { return slices.ContainsFunc(m.decls, pending) })
}

// substitutePage returns a copy of the @page rule p, its pending values
// substituted with vars.
func (cs *computeState) substitutePage(p *pageRule, vars map[string][]token) *pageRule {
	out := *p
	out.decls = slices.Clone(p.decls)
	for i, d := range out.decls {
		if d.pending != nil {
			out.decls[i] = cs.pageDescriptorOf(d.pending, vars)
			out.decls[i].important = d.important
		}
	}
	out.context = cs.substituteDecls(p.context, vars)
	out.margins = slices.Clone(p.margins)
	for i, m := range out.margins {
		out.margins[i].decls = cs.substituteDecls(m.decls, vars)
	}
	return &out
}

// pageDescriptorOf returns the page box descriptor d, its value
// substituted with vars: its initial value when it is invalid then.
func (cs *computeState) pageDescriptorOf(d *Declaration, vars map[string][]token) pageDecl {
	budget := maxVarTokens
	v, ok := cs.substitute(d.pending, func(name string) ([]token, bool) {
		x, ok := vars[name]
		return x, ok
	}, &budget)
	if ok {
		c := &declCtx{baseURL: d.base, quirks: d.quirks}
		pd, ok := parsePageDescriptor(d.Property, v, c)
		for _, w := range c.warns {
			cs.warns.add(w)
		}
		if ok {
			cs.holdPage(budget)
			return pd
		}
		cs.warns.add(Warning{Code: warn.CSSInvalid, Effect: warn.Approximated, Message: "a var() value for @page " + d.Property + " is invalid after substitution; the descriptor takes its initial value"})
	}
	initial := "initial"
	switch {
	case d.Property == "marks":
		initial = "none"
	case d.Property == "page-orientation":
		initial = "upright"
	case strings.HasPrefix(d.Property, "margin"):
		initial = "0"
	case !strings.HasPrefix(d.Property, "background"):
		initial = "auto"
	}
	v, _ = parseComponentValues(initial, nil)               // a keyword or a number, which the budget need not charge
	pd, _ := parsePageDescriptor(d.Property, v, &declCtx{}) // the initial values are valid
	return pd
}

// substituteDecls returns decls with the pending values substituted with
// vars: a value invalid then computes as unset (CSS Variables 1, 3.1).
func (cs *computeState) substituteDecls(decls []Declaration, vars map[string][]token) []Declaration {
	out := slices.Clone(decls)
	for i := range out {
		d := &out[i]
		if len(d.pending) == 0 {
			continue
		}
		budget := maxVarTokens
		es := cs.expandDecl(d, vars, &budget)
		cs.holdPage(budget)
		if es == nil {
			for _, id := range longhandsOf(d.Property) {
				es = append(es, entry{id: id, v: wideUnset})
			}
		}
		d.entries, d.pending = es, nil
	}
	return out
}

// holdPage charges the conversion's budget for a value of an @page rule
// kept as long as the resolver, whose substitution left budget tokens of
// [maxVarTokens].
func (cs *computeState) holdPage(budget int) {
	cs.mem.Take(1, expandedCost+int64(maxVarTokens-budget)*heldTokenCost, "values of custom properties") // a refusal cancels the conversion's context
}
