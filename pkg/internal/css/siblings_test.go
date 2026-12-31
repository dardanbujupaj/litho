package css

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// slowMatch reports whether n matches the complex selector s by the
// definition of its combinators (Selectors 4, 15), every candidate tried.
// anchor is the anchor of a relative selector, nil for another.
func slowMatch(m *matcher, s *complexSel, i int, n, anchor *html.Node) bool {
	if !slowCompound(m, &s.parts[i], n) {
		return false
	}
	comb := s.lead
	if i > 0 {
		comb = s.combs[i-1]
	} else if anchor == nil {
		return true
	}
	at := func(p *html.Node) bool {
		if i == 0 {
			return p == anchor
		}
		return slowMatch(m, s, i-1, p, anchor)
	}
	switch comb {
	case '>':
		return isElement(n.Parent) && at(n.Parent)
	case '+':
		p := prevElement(n)
		return p != nil && at(p)
	case '~':
		for p := prevElement(n); p != nil; p = prevElement(p) {
			if at(p) {
				return true
			}
		}
		return false
	}
	for p := n.Parent; isElement(p); p = p.Parent {
		if at(p) {
			return true
		}
	}
	return false
}

func slowCompound(m *matcher, c *compound, n *html.Node) bool {
	plain := *c
	plain.pseudos = nil
	if !m.compound(&plain, n) {
		return false
	}
	for i := range c.pseudos {
		p := &c.pseudos[i]
		ok := false
		switch p.kind { //nolint:exhaustive // the selectors of the test hold no other
		case psHas:
			top := n
			for top.Parent != nil {
				top = top.Parent
			}
			for e := range top.Descendants() {
				for _, a := range p.args {
					ok = ok || e.Type == html.ElementNode && slowMatch(m, a, len(a.parts)-1, e, n)
				}
			}
		case psNthChild, psNthLastChild:
			of := func(e *html.Node) bool { return slowMatch(m, p.of[0], len(p.of[0].parts)-1, e, nil) }
			at := 1
			for e := range n.Parent.ChildNodes() {
				before := e.Type == html.ElementNode && m.infoOf(e).index < m.infoOf(n).index
				after := e.Type == html.ElementNode && m.infoOf(e).index > m.infoOf(n).index
				if (p.kind == psNthChild && before || p.kind == psNthLastChild && after) && of(e) {
					at++
				}
			}
			ok = of(n) && nthMatches(p.a, p.b, at)
		}
		if !ok {
			return false
		}
	}
	return true
}

// TestSiblingSelectorsMatchTheirDefinition compares the answers the matcher
// keeps for the siblings of a parent with those of every candidate tried, over
// random trees, the elements asked in the order of the tree and out of it.
func TestSiblingSelectorsMatchTheirDefinition(t *testing.T) {
	t.Parallel()
	selectors := []string{
		".a ~ .b", ".a ~ .b ~ .c", ".a > .b ~ .c", ".a .b ~ .c", ".a ~ .b .c", ".a + .b ~ .c", ".a ~ .b + .c",
		":nth-child(2n+1 of .a)", ":nth-last-child(3n+2 of .b)", ":nth-child(-n+4 of .a ~ .b)",
		".a:has(~ .b)", ".a:has(~ .b ~ .c)", ".a:has(~ .b .c)", ".a:has(~ .b + .c)", ".a:has(+ .b)", ".a:has(+ .b ~ .c)",
		".a:has(+ .b .c)", ".a:has(.b ~ .c)", ".a:has(> .b ~ .c)", ".a:has(.b .c)", ".a:has(> .b)", ".a:has(~ .b > .c ~ .a)",
		".a:has(~ .b:nth-child(2 of .b))", ".d ~ .a", ".a:has(~ .d)", ".a:has(.d ~ .b)", ".a:has(~ .d ~ .b)", ".a:has(~ .b ~ .d)",
	}
	rnd := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a fixed sequence, for a test that repeats itself
	for range 6 {
		var b strings.Builder
		var build func(depth int)
		build = func(depth int) {
			for range 1 + rnd.IntN(40) {
				fmt.Fprintf(&b, "<i class=%c>x", "aaabbbcccd"[rnd.IntN(10-rnd.IntN(2))])
				if depth < 2 && rnd.IntN(12) == 0 {
					build(depth + 1)
				}
				b.WriteString("</i>")
			}
		}
		build(0)
		var els []*html.Node
		for e := range parseHTML(t, b.String()).Descendants() {
			if e.Type == html.ElementNode && e.Data == "i" {
				els = append(els, e)
			}
		}
		for _, src := range selectors {
			toks, _ := parseComponentValues(src, nil)
			sels, err := parseSelectorList(toks, false)
			if err != nil {
				t.Fatalf("%s does not parse", src)
			}
			s, slow := sels[0], newMatcher("", 0, false, nil)
			inOrder, shuffled := newMatcher("", 0, false, nil), newMatcher("", 0, false, nil)
			ask := func(m *matcher, e *html.Node) {
				if got, want := m.matches(s, e), slowMatch(slow, s, len(s.parts)-1, e, nil); got != want {
					t.Fatalf("%s on element %d of %s: %v, want %v", src, slow.infoOf(e).index, b.String(), got, want)
				}
			}
			for _, e := range els {
				ask(inOrder, e)
			}
			for _, i := range rnd.Perm(len(els)) {
				ask(shuffled, els[i])
			}
		}
	}
}

// TestSiblingSelectorsTakeStepsWithTheSiblings bounds the compound tests of
// the selectors that look at the siblings of an element: twice the siblings
// take about twice the tests.
func TestSiblingSelectorsTakeStepsWithTheSiblings(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		".none ~ li", ".none ~ .x ~ li", "li:nth-child(2n of .x)", "li:nth-last-child(2n of .x)", "li:has(~ .none)", "li:has(~ .last)",
		"li:has(~ .none ~ .x)", "li:has(~ .x ~ .last)", "li:has(~ .x b)", "ul:has(.none ~ li)", "li:has(~ .none .none)",
	} {
		steps := func(n int) int {
			root := parseHTML(t, "<ul>"+strings.Repeat("<li class=x>a</li>", n)+"<li class=last>")
			toks, _ := parseComponentValues(src, nil)
			sels, err := parseSelectorList(toks, false)
			if err != nil {
				t.Fatalf("%s does not parse", src)
			}
			m := newMatcher("", 0, false, nil)
			for e := range root.Descendants() {
				if e.Type == html.ElementNode {
					m.matches(sels[0], e)
				}
			}
			return m.steps
		}
		if one, two := steps(1000), steps(2000); two > one*5/2 {
			t.Errorf("%s: %d steps over 1000 siblings, %d over 2000", src, one, two)
		}
	}
}
