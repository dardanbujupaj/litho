package css

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// reuseVarsDoc repeats elements that declare and read custom properties:
// under one parent, under parents of other values, in style attributes, and
// with values that depend on the element.
func reuseVarsDoc() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><body>`)
	for i := range 6 {
		fmt.Fprintf(&b, `<section class="s%d">`, i%3)
		for j := range 4 {
			fmt.Fprintf(&b, `<div class="card"><p class="lead">a <b class="ring">b</b></p><p data-w="%d" class="attr">c</p><p class="count">d</p></div>`, j)
			fmt.Fprintf(&b, `<div class="card" style="--pad:%dpt"><p class="lead">e</p><p class="len">f</p></div>`, j)
			fmt.Fprintf(&b, `<p data-w="%d" class="direct">g</p><p class="moves">h<b class="ring">i</b></p>`, j)
			fmt.Fprintf(&b, `<div class="w%d"><div class="box"><p class="cq">j</p></div></div>`, j)
		}
		b.WriteString(`</section>`)
	}
	return b.String()
}

const reuseVarsCSS = `
@property --len { syntax: "<length>"; inherits: true; initial-value: 1px }
@property --own { syntax: "<number>"; inherits: false; initial-value: 0.5 }
:root { --pad: 3pt; --tone: teal; --name: grow }
*, ::before, ::after { --shadow: 0 0 #0000; --ring: 0 0 #0000 }
.s1 { --tone: red; font-size: 13pt } .s2 { --pad: 5pt; --own: 1 }
.card { padding: var(--pad); opacity: var(--own) } .card::before { content: "x"; --ring: 0 0 1pt red; box-shadow: var(--ring) }
.lead { color: var(--tone); --len: 2em; text-indent: var(--len); margin-top: var(--none, 2pt) }
.ring { font-size: 30pt; text-indent: var(--len); --ring: 0 0 0 1pt var(--tone); box-shadow: var(--shadow), var(--ring) }
.attr { --w: attr(data-w px); width: var(--w) } .count { --n: sibling-index(); order: var(--n) }
.direct { width: attr(data-w px); order: sibling-index() }
.len { --len: 3em; font-size: 20pt; text-indent: var(--len) }
.moves { animation: var(--name) 1s } @keyframes grow { from { --tone: blue } to { --tone: lime } }
`

// reuseContainerCSS makes elements of the same declarations read the size of
// containers of the same style.
const reuseContainerCSS = `
:root { --unit: 10cqw } .box { container-type: inline-size } .cq { width: var(--unit) }
`

// reuseTriesCSS makes elements of the same declarations take the custom
// properties of a @position-try rule from their parents.
const reuseTriesCSS = `
.w1 { --pad: 1pt } .w2 { --pad: 2pt } .w1, .w2 { color: red }
.box { position: absolute; position-try-fallbacks: --below } @position-try --below { margin-top: var(--pad) }
`

// TestCompute_ReuseUnderCustomProperties checks that the elements that share
// their custom properties, and the style computed with them, compute as each one
// alone does, with the same warnings.
func TestCompute_ReuseUnderCustomProperties(t *testing.T) {
	t.Parallel()
	doc := parseHTML(t, reuseVarsDoc())
	for name, sheet := range map[string]string{"values": reuseVarsCSS, "containers": reuseContainerCSS, "position options": reuseTriesCSS} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sameWithoutReuse(t, doc, sheet)
		})
	}
}

// sameWithoutReuse compares every style of doc under sheet with that computed
// for each element alone.
func sameWithoutReuse(t *testing.T, doc *html.Node, sheet string) {
	t.Helper()
	r := NewResolver(a4, []Sheet{{Sheet: HTMLUserAgent(), Origin: UserAgent}, {Sheet: mustParse(t, sheet), Origin: Author}})
	opts := ComputeOptions{Hints: HTMLHints, ContainerSize: func(n *html.Node) (float64, float64, bool) {
		v, _ := attr(n.Parent, "class")
		return 100 * float64(v[1]-'0'), 50, true // the width its class numbers
	}}
	reused, err := r.Compute(context.Background(), doc, opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.noReuse = true
	each, err := r.Compute(context.Background(), doc, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(reused.styles) != len(each.styles) || len(reused.pseudo) != len(each.pseudo) {
		t.Fatalf("got %d styles and %d pseudo-element styles, want %d and %d", len(reused.styles), len(reused.pseudo), len(each.styles), len(each.pseudo))
	}
	for n, st := range each.styles {
		if !reflect.DeepEqual(reused.styles[n], st) {
			t.Errorf("style of <%s %v> differs when reused", n.Data, n.Attr)
		}
	}
	for k, st := range each.pseudo {
		if !reflect.DeepEqual(reused.pseudo[k], st) {
			t.Errorf("style of <%s>'s pseudo-element %d differs when reused", k.n.Data, k.which)
		}
	}
	if !reflect.DeepEqual(reused.Warnings(), each.Warnings()) {
		t.Errorf("warnings differ:\n%v\n%v", reused.Warnings(), each.Warnings())
	}
}

// TestCustomPropertiesOnEveryElementAreShared bounds what a sheet that
// declares custom properties on every element takes: the elements of one place
// share one map of them, and one style.
func TestCustomPropertiesOnEveryElementAreShared(t *testing.T) {
	t.Parallel()
	var sheet strings.Builder
	sheet.WriteString("*{")
	for i := range 100 {
		fmt.Fprintf(&sheet, "--v%d:%d;", i, i)
	}
	sheet.WriteString("}p{margin-top:var(--v7)}b{--v8:9;order:var(--v8)}")
	sheet.WriteString("p::first-letter{color:red}") // keeps the state of the call
	r := NewResolver(a4, []Sheet{{Sheet: mustParse(t, sheet.String()), Origin: Author}})
	doc := parseHTML(t, "<body>"+strings.Repeat("<div><p>a<b>b</b></p></div>", 500))
	c, err := r.Compute(context.Background(), doc, ComputeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	maps := map[string]map[uintptr]bool{"div": {}, "p": {}, "b": {}}
	for n, vars := range c.re.cs.vars {
		if maps[n.Data] != nil {
			maps[n.Data][mapAddress(vars)] = true
		}
	}
	for tag, held := range maps {
		if len(held) != 1 {
			t.Errorf("the 500 <%s> hold %d maps of custom properties, want 1", tag, len(held))
		}
	}
}
