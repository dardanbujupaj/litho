package css

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// matchLast matches the rules of the author sheet src against the last p of
// the document doc, returning its declarations and the steps they took. The
// last style element of doc owns the sheet.
func matchLast(t *testing.T, src, doc string) (decls, steps int) {
	t.Helper()
	sheet := Sheet{Sheet: mustParse(t, src), Origin: Author}
	var p *html.Node
	for n := range parseHTML(t, doc).Descendants() {
		switch {
		case isHTML(n, "p"):
			p = n
		case isHTML(n, "style"):
			sheet.Owner = n
		}
	}
	r := NewResolver(a4, []Sheet{sheet})
	cs := &computeState{r: r, m: newMatcher("", 0, false, nil), anc: &ancestorFilter{}, elem: 1,
		stamp: make([]int, len(r.rules)), spec: make([]uint32, len(r.rules)), prox: make([]int32, len(r.rules))}
	for a := p.Parent; isElement(a); a = a.Parent {
		cs.anc.push(a)
	}
	return len(cs.match(p, &r.elems)), cs.m.steps
}

// TestScope_RootsAreFoundOnceForABlock bounds the steps the rules of one @scope
// block take on an element: the ancestors are searched for a scoping root once,
// not for each rule.
func TestScope_RootsAreFoundOnceForABlock(t *testing.T) {
	t.Parallel()
	const rules, depth = 100, 50
	got, steps := matchLast(t, "@scope(.card){"+strings.Repeat("p{color:red}", rules)+"}", "<div class=card>"+strings.Repeat("<div>", depth)+"<p>a")
	if got != rules {
		t.Fatalf("%d declarations match, want %d", got, rules)
	}
	// Each selector is matched relative to the root, up to it.
	if want := 2 * (rules + 1) * (depth + 2); steps > want {
		t.Errorf("%d steps, want at most %d", steps, want)
	}
}

// TestScope_ImplicitRootSearchIsCharged counts the ancestors an @scope rule
// without a prelude walks for its root, which tests no selector on them: the
// matcher looks at its context every so many steps.
func TestScope_ImplicitRootSearchIsCharged(t *testing.T) {
	t.Parallel()
	const blocks, depth = 100, 80
	got, steps := matchLast(t, strings.Repeat("@scope{p{color:red}}", blocks), "<body><div><style></style></div>"+strings.Repeat("<div>", depth)+"<p>a")
	if got != 0 {
		t.Fatalf("%d declarations match outside the scope", got)
	}
	if want := blocks * depth / passedOverPerStep; steps < want {
		t.Errorf("%d steps, want at least %d", steps, want)
	}
}
