package css

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// TestScope_RootsAreFoundOnceForABlock bounds the steps the rules of one @scope
// block take on an element: the ancestors are searched for a scoping root once,
// not for each rule.
func TestScope_RootsAreFoundOnceForABlock(t *testing.T) {
	t.Parallel()
	const rules, depth = 100, 50
	r := NewResolver(a4, []Sheet{{Sheet: mustParse(t, "@scope(.card){"+strings.Repeat("p{color:red}", rules)+"}"), Origin: Author}})
	doc := parseHTML(t, "<div class=card>"+strings.Repeat("<div>", depth)+"<p>a")
	cs := &computeState{r: r, m: newMatcher("", 0, false, nil), anc: &ancestorFilter{}, elem: 1,
		stamp: make([]int, len(r.rules)), spec: make([]uint32, len(r.rules)), prox: make([]int32, len(r.rules))}
	var p *html.Node
	for n := range doc.Descendants() {
		if isHTML(n, "p") {
			p = n
		}
	}
	for a := p.Parent; isElement(a); a = a.Parent {
		cs.anc.push(a)
	}
	if got := len(cs.match(p, &r.elems)); got != rules {
		t.Fatalf("%d declarations match, want %d", got, rules)
	}
	// Each selector is matched relative to the root, up to it.
	if want := 2 * (rules + 1) * (depth + 2); cs.m.steps > want {
		t.Errorf("%d steps, want at most %d", cs.m.steps, want)
	}
}
