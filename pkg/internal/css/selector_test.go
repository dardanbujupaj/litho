package css

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

const selectorDoc = `<!doctype html><html lang="en"><body>
<div id="d1" class="a b" title="hello world" data-x="en-US">
  <p id="p1">first</p>
  <p id="p2" class="b">second</p>
  <span id="s1"></span>
  <p id="p3" lang="fr-CA">third <!-- c --></p>
  <p id="p4"><!-- only a comment --></p>
</div>
<ul id="list"><li id="l1">1</li><li id="l2">2</li><li id="l3">3</li><li id="l4">4</li><li id="l5">5</li></ul>
<a id="link" href="/x">x</a><a id="anchor" name="y">y</a>
<form><input id="cb" type="checkbox" checked><input id="dis" disabled><fieldset disabled><legend><input id="inleg"></legend><input id="infs"></fieldset></form>
<svg id="svg"><rect id="rect"/></svg>
</body></html>`

// matching returns the ids of the elements sel matches, in document order.
func matching(t *testing.T, doc *html.Node, sel string) []string {
	t.Helper()
	l, _ := parseComponentValues(sel, nil)
	list, err := parseSelectorList(trimWS(l), false)
	if err != nil {
		t.Fatalf("%s: does not parse (%q)", sel, err.unsupported)
	}
	m := newMatcher("", 0, false, nil)
	var out []string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && m.anyMatches(list, n) {
			if id, ok := attr(n, "id"); ok {
				out = append(out, id)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

func TestSelector_Matches(t *testing.T) {
	t.Parallel()
	doc := parseHTML(t, selectorDoc)
	tests := []struct{ sel, want string }{
		{"p", "p1 p2 p3 p4"},
		{"*.b", "d1 p2"},
		{".a.b", "d1"},
		{"#p2.b", "p2"},
		{"div > p", "p1 p2 p3 p4"},
		{"body p", "p1 p2 p3 p4"},
		{"p + p", "p2 p4"},
		{"p ~ p", "p2 p3 p4"},
		{"p ~ span", "s1"},
		{"[title]", "d1"},
		{"[title='hello world']", "d1"},
		{"[title~=world]", "d1"},
		{"[data-x|=en]", "d1"},
		{"[title^=hel]", "d1"},
		{"[title$=rld]", "d1"},
		{"[title*='o w']", "d1"},
		{"[title='HELLO WORLD' i]", "d1"},
		{"[title='HELLO WORLD']", ""},
		{"input[type=CHECKBOX]", "cb"},
		{"li:first-child", "l1"},
		{"li:last-child", "l5"},
		{"span:only-of-type", "s1"},
		{"p:first-of-type", "p1"},
		{"p:last-of-type", "p4"},
		{"li:nth-child(2n+1)", "l1 l3 l5"},
		{"li:nth-child(even)", "l2 l4"},
		{"li:nth-child(-n+2)", "l1 l2"},
		{"li:nth-last-child(1)", "l5"},
		{"p:nth-of-type(2)", "p2"},
		{"p:nth-last-of-type(2)", "p3"},
		{"div :nth-child(2 of .b)", ""},
		{"div :nth-child(1 of .b)", "p2"},
		{"#d1 :empty", "s1 p4"},
		{"li:not(:first-child):not(:last-child)", "l2 l3 l4"},
		{":is(#p1, #p3)", "p1 p3"},
		{":where(#p1, :unknown-thing)", "p1"},
		{"a:link", "link"},
		{"a:any-link", "link"},
		{"a:hover, a:visited, a:focus, a:active", ""},
		{"p:lang(fr)", "p3"},
		{"p:lang(en)", "p1 p2 p4"},
		{":checked", "cb"},
		{"input:disabled", "dis infs"},
		{"input:enabled", "cb inleg"},
		{":root", ""},
		{"svg rect", "rect"},
		{"ns|p, |p", ""},
		{"*|span", "s1"},
		{"[*|title], [|data-x]", "d1"},
		{"p::before", ""},
		{"li:nth-child(n+6)", ""},
	}
	for _, tt := range tests {
		got := strings.Join(matching(t, doc, tt.sel), " ")
		if got != tt.want {
			t.Errorf("%s matches %q, want %q", tt.sel, got, tt.want)
		}
	}
	if got := matching(t, doc, ":root"); got != nil {
		t.Errorf(":root matched %v; the root has no id", got)
	}
	if html := byTag(doc, "html"); !newMatcher("", 0, false, nil).anyMatches(mustSelectors(t, ":root"), html) {
		t.Errorf(":root does not match <html>")
	}
}

func mustSelectors(t *testing.T, sel string) []*complexSel {
	t.Helper()
	l, _ := parseComponentValues(sel, nil)
	list, err := parseSelectorList(trimWS(l), false)
	if err != nil {
		t.Fatalf("%s: does not parse", sel)
	}
	return list
}

func TestSelector_Invalid(t *testing.T) {
	t.Parallel()
	for _, sel := range []string{
		"", "p,", ",p", "p >", "> p", "#1a", ".", "p..q", "[", "[a=]", "[a=b c]", "p:unknown",
		":nth-child(foo)", "::before p", "::before.x", ":not(::before)", "p:has(a:has(b))", "p:has(::before)",
		"a || b", "p::unknown", ":not()", ":lang()", ":lang(en,)", ":lang(,en)", ":lang(en,,fr)",
	} {
		l, _ := parseComponentValues(sel, nil)
		if _, err := parseSelectorList(trimWS(l), false); err == nil {
			t.Errorf("%q parses", sel)
		}
	}
	l, _ := parseComponentValues("a:heading", nil)
	if _, err := parseSelectorList(l, false); err == nil || err.unsupported != ":heading" {
		t.Errorf("a:heading error = %+v, want unsupported :heading", err)
	}
}

func TestSelector_Specificity(t *testing.T) {
	t.Parallel()
	tests := []struct {
		sel     string
		a, b, c int
	}{
		{"*", 0, 0, 0},
		{"li", 0, 0, 1},
		{"ul li", 0, 0, 2},
		{"ul ol+li", 0, 0, 3},
		{"h1 + *[rel=up]", 0, 1, 1},
		{"ul ol li.red", 0, 1, 3},
		{"li.red.level", 0, 2, 1},
		{"#x34y", 1, 0, 0},
		{"#s12:not(FOO)", 1, 0, 1},
		{".foo :is(.bar, #baz)", 1, 1, 0},
		{":where(#a, .b) p", 0, 0, 1},
		{"p::before", 0, 0, 2},
		{"li:nth-child(2n of .x, #y)", 1, 1, 1},
		{"a:hover", 0, 1, 1},
	}
	for _, tt := range tests {
		s := mustSelectors(t, tt.sel)[0]
		a, b, c := unpackSpec(s.spec)
		if a != tt.a || b != tt.b || c != tt.c {
			t.Errorf("%s: specificity (%d,%d,%d), want (%d,%d,%d)", tt.sel, a, b, c, tt.a, tt.b, tt.c)
		}
	}
}

func TestSelector_UnsupportedWarned(t *testing.T) {
	t.Parallel()
	s := mustParse(t, `p:heading { color: red } p { color: blue }`)
	if len(s.rules) != 1 || !hasWarning(s.Warnings(), warn.CSSUnsupported, ":heading") {
		t.Errorf("rules %d warnings %v", len(s.rules), s.Warnings())
	}
}

// TestSelector_ChromiumRefusals checks that the selectors Selectors 4
// defines and Chromium does not parse drop their rule with a warning.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 keeps no rule of
//     :lang("en"), :lang(en, fr), :target-within, [a="b" s], :matches(p),
//     :heading or a || b, and keeps :is(p, :bogus) and :is(p, ::before)
//     as :is(p).
func TestSelector_ChromiumRefusals(t *testing.T) {
	t.Parallel()
	for _, sel := range []string{`p:lang("en")`, `p:lang(en, fr)`, `p:target-within`, `p[a="b" s]`, `p:matches(a)`} {
		s := mustParse(t, sel+` { color: red }`)
		if len(s.rules) != 0 || len(s.Warnings()) == 0 {
			t.Errorf("%s: rules %d warnings %v", sel, len(s.rules), s.Warnings())
		}
	}
	for _, sel := range []string{`:is(p, ::before)`, `:where(p, :bogus)`} {
		if s := mustParse(t, sel+` { color: red }`); len(s.rules) != 1 {
			t.Errorf("%s: rules %d", sel, len(s.rules))
		}
	}
}

// TestMatcher_DoesNotBacktrack matches chains of combinators that hold in
// millions of ways and fail at their left end in about as many steps as
// compounds times elements.
func TestMatcher_DoesNotBacktrack(t *testing.T) {
	t.Parallel()
	const deep, chain = 200, 30
	doc := parseHTML(t, strings.Repeat("<div><p></p>", deep)+"<b></b>"+strings.Repeat("</div>", deep)+strings.Repeat("<i></i>", deep)+"<u></u>")
	for sel, tag := range map[string]string{
		"span " + strings.Repeat("div ", chain) + "b":               "b",
		"span " + strings.Repeat("div > div ", chain) + "b":         "b",
		"span ~ " + strings.Repeat("i ~ ", chain) + "u":             "u",
		"body:has(> span " + strings.Repeat("div ", chain) + "b)":   "body",
		"body:has(> span ~ " + strings.Repeat("i ~ ", chain) + "u)": "body",
		"span " + strings.Repeat("p + div ", chain) + "b":           "b",
	} {
		m := newMatcher("", 0, false, nil)
		if m.anyMatches(mustSelectors(t, sel), byTag(doc, tag)) {
			t.Errorf("%.40s matched", sel)
		}
		if m.steps > 4*deep*chain {
			t.Errorf("%.40s took %d steps", sel, m.steps)
		}
	}
}

// TestMatcher_StopsLikeTheFullSearch compares the matcher, which stops where a
// failure rules out the elements left to try, with one that tries them all.
func TestMatcher_StopsLikeTheFullSearch(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	tags := []string{"a", "b", "i"}
	var full func(s *complexSel, i int, n *html.Node) bool
	m := newMatcher("", 0, false, nil)
	full = func(s *complexSel, i int, n *html.Node) bool {
		if n == nil || !m.compound(&s.parts[i], n) {
			return false
		}
		if i == 0 {
			return true
		}
		step, once := parentElement, false
		switch s.combs[i-1] {
		case '>':
			once = true
		case '+':
			step, once = prevElement, true
		case '~':
			step = prevElement
		}
		for p := step(n); p != nil; p = step(p) {
			if full(s, i-1, p) {
				return true
			}
			if once {
				break
			}
		}
		return false
	}
	hits := 0
	for range 1000 {
		var b strings.Builder
		open := []string{}
		for range 14 {
			if len(open) > 0 && rng.IntN(2) == 0 {
				b.WriteString("</x-" + open[len(open)-1] + ">")
				open = open[:len(open)-1]
				continue
			}
			tag := tags[rng.IntN(len(tags))]
			b.WriteString("<x-" + tag + ">")
			open = append(open, tag)
		}
		doc := parseHTML(t, b.String())
		var sel strings.Builder
		for i := range 2 + rng.IntN(4) {
			if i > 0 {
				sel.WriteString([]string{" ", " > ", " + ", " ~ "}[rng.IntN(4)])
			}
			sel.WriteString("x-" + tags[rng.IntN(len(tags))])
		}
		s := mustSelectors(t, sel.String())[0]
		var walk func(n *html.Node)
		walk = func(n *html.Node) {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode {
					want := full(s, len(s.parts)-1, c)
					if got := m.matches(s, c); got != want {
						t.Fatalf("%s on %s of %s: %v, want %v", sel.String(), c.Data, b.String(), got, want)
					}
					if want {
						hits++
					}
				}
				walk(c)
			}
		}
		walk(doc)
	}
	if hits < 100 {
		t.Errorf("%d matches compared, want 100 at least", hits)
	}
}

// TestSelector_ClassListSplitsOnASCIIWhitespace locks the class and ~=
// word lists to ASCII whitespace (Selectors 4, 6.3 and 6.6; HTML,
// 2.3.8): a no-break space stays inside a class name, for the subject and
// for its ancestors alike.
func TestSelector_ClassListSplitsOnASCIIWhitespace(t *testing.T) {
	t.Parallel()
	c := compute(t, "<div class=\"a b\"><p id=d>x</p></div><p id=s class=\"a b\">y</p>",
		`.a\a0 b p { font-size: 20px } p.a\a0 b { text-indent: 2px } [class~=a] { font-weight: 700 }`)
	if d := c.of("d"); d.FontSize != 15 {
		t.Errorf("descendant font size %v, want the ancestor's class to match", d.FontSize)
	}
	if s := c.of("s"); s.FontWeight != 400 {
		t.Errorf("[class~=a] matched the class a b: weight %v", s.FontWeight)
	}
}

// TestCompute_OneElementStopsWithTheContext ends the matching of an element
// that thousands of rules search the subtree of, not only the walk from one
// element to the next.
func TestCompute_OneElementStopsWithTheContext(t *testing.T) {
	root := parseHTML(t, "<div>"+strings.Repeat("<b></b>", 80)+"</div>")
	var rules strings.Builder
	for i := range stepsPerCheck / 40 {
		fmt.Fprintf(&rules, "div:has(> .x%d) { color: red }\n", i)
	}
	r := NewResolver(a4, []Sheet{{Sheet: mustParse(t, rules.String()), Origin: Author}})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Compute(ctx, root, ComputeOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Compute: %v, want the context's error", err)
	}
}

// TestSelector_HasChargesWhatItKeeps checks that the answers :has() keeps are
// charged, and that a short search keeps none: a rule tested on an element
// costs no memory.
func TestSelector_HasChargesWhatItKeeps(t *testing.T) {
	t.Parallel()
	const elements, rules = 400, 200
	held := func(children string) int64 {
		var css strings.Builder
		for i := range rules {
			fmt.Fprintf(&css, "div:has(> .x%d) { color: red }\n", i)
		}
		r := NewResolver(a4, []Sheet{{Sheet: mustParse(t, css.String()), Origin: Author}})
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 30})
		defer done()
		if _, err := r.Compute(ctx, parseHTML(t, strings.Repeat("<div>"+children+"</div>", elements)), ComputeOptions{}); err != nil {
			t.Fatal(err)
		}
		return mem.Held()
	}
	short, long := held("<i></i>"), held(strings.Repeat("<i></i>", 20))
	if short > elements*rules {
		t.Errorf("%d bytes held for short searches", short)
	}
	if long < elements*rules*hasProbeCost {
		t.Errorf("%d bytes held for long searches, want at least %d", long, elements*rules*hasProbeCost)
	}
}
