package html

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestParseTree_BoundsTheElementsMadeAgain holds a source of a few kilobytes
// whose open elements the parser makes again in every paragraph to the memory
// budget, before the tree is made.
func TestParseTree_BoundsTheElementsMadeAgain(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "<b id=%d>", i)
	}
	b.WriteString(strings.Repeat("<p>x", 2000))
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
	defer done()
	if _, err := ParseTree(ctx, b.String()); !errors.Is(err, limits.ErrMemoryBudget) || mem.Peak() > 32<<20 {
		t.Errorf("err = %v at %d bytes, want the budget's", err, mem.Peak())
	}
	// Closed in their paragraph, they are made once.
	ctx, mem, done = limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
	defer done()
	if _, err := ParseTree(ctx, strings.Repeat("<p><b><i><a href=x>word</a></i></b> text</p>", 10_000)); err != nil || mem.Held() != 0 {
		t.Errorf("a plain document: %v, %d bytes still charged", err, mem.Held())
	}
}

// TestParsedCost_EndTagsClose holds the count of a table of links to that of the
// same table alone, whatever its page holds beside it, and that of a source whose
// formats stay open well past it: none of these hides them.
func TestParsedCost_EndTagsClose(t *testing.T) {
	t.Parallel()
	const rows = 3000
	links := func(extra, inTable string) string {
		var b strings.Builder
		b.WriteString(extra + "<table>" + inTable)
		for i := range rows {
			fmt.Fprintf(&b, `<tr><td>%d</td><td><a href="/item/%d">Item %d</a></td><td><b>x</b></td></tr>`, i, i, i)
		}
		return b.String() + "</table>"
	}
	var formats strings.Builder
	for i := range 400 {
		fmt.Fprintf(&formats, "<b id=%d>", i)
	}
	plain := parsedCost(links("", ""), 1<<40)
	for name, tc := range map[string]struct{ extra, inTable, hides string }{
		"caption":            {inTable: "<caption>c</caption>", hides: "<table><caption>%s</b></caption></table>"},
		"colgroup":           {inTable: "<colgroup><col><col></colgroup>", hides: "<table><colgroup><col></colgroup></table>"},
		"cell left open":     {inTable: "<tbody><tr><td>x</tbody>", hides: "<table><tbody><tr><td></b></tbody></table>"},
		"svg":                {extra: `<svg><title>t</title><path d="M0 0"><circle r=4 /></svg>`, hides: "<svg></b></svg>"},
		"svg holding HTML":   {extra: `<svg><foreignObject><div><b>x</b><p>y</p></div></foreignObject></svg>`, hides: "<svg><foreignObject><div></b></div></foreignObject></svg>"},
		"svg left by a <p>":  {extra: `<svg><g><p>x</p>`, hides: "<svg><g><p></b></p>"},
		"math":               {extra: `<math><mi>x</mi><mtext><b>y</b></mtext></math>`, hides: "<math><mi></b></mi></math>"},
		"select":             {extra: "<select><option>a<option>b</select>", hides: "<select><option></b></select>"},
		"template":           {extra: "<template><tr><td><b>x</b></td></tr></template>", hides: "<template></b></template>"},
		"object":             {extra: "<object data=x><param name=y><p>z</object>", hides: "<object></b></object>"},
		"a comment in style": {extra: "<style>/* <b> */</style>", hides: "<select></b></select><style><!--</style>"},
	} {
		if got := parsedCost(links(tc.extra, tc.inTable), 1<<40); got > plain+plain/50 {
			t.Errorf("%s: %d bytes counted, %d without it", name, got, plain)
		}
		// Every end tag of hides leaves the 400 formats before it open.
		src := formats.String() + strings.ReplaceAll(tc.hides, "%s", "")
		if name != "svg left by a <p>" && name != "caption" {
			src = formats.String() + strings.Repeat(tc.hides, 400)
		}
		src += strings.Repeat("<p>x", rows)
		if got := parsedCost(src, 1<<40); got < 50*rows*parsedNodeCost {
			t.Errorf("%s: %d bytes counted with 400 formats open", name, got)
		}
	}
}

// TestParsedCost_CoversTheTree holds [parsedCost] over what the parser makes
// of sources of random tags, nested and closed in any order.
func TestParsedCost_CoversTheTree(t *testing.T) {
	t.Parallel()
	tags := []string{
		"b", "i", "a", "font", "nobr", "b", "i", "p", "div", "span", "table", "tr", "td", "th", "tbody", "caption", "col",
		"svg", "math", "mtext", "foreignObject", "title", "select", "option", "button", "template", "li", "ul", "h1", "form",
		"object", "marquee", "br", "input", "textarea", "script", "style", "body", "html", "head", "dd", "address",
		"thead", "tfoot", "colgroup", "desc", "g", "annotation-xml encoding=text/html", "annotation-xml", "mglyph", "optgroup", "font size=2",
	}
	for seed := range uint64(20000) {
		r := rand.New(rand.NewPCG(seed, 1)) //nolint:gosec // a repeatable source, no secret
		var b strings.Builder
		some := make([]string, 2+r.IntN(8))
		for i := range some {
			some[i] = tags[r.IntN(len(tags))]
		}
		for range 20 + r.IntN(200) {
			switch name := some[r.IntN(len(some))]; r.IntN(5) {
			case 0, 1:
				b.WriteString("<" + name + ">")
			case 2:
				fmt.Fprintf(&b, "<%s id=%d%s>", name, r.IntN(9), strings.Repeat(" a b c d", r.IntN(3)))
			case 3:
				b.WriteString("</" + strings.Fields(name)[0] + ">")
			case 4:
				b.WriteString([]string{"x", "x", "<!--", "-->", "<![CDATA[", "]]>"}[r.IntN(6)])
			}
		}
		// What stays open is made again in each paragraph after it.
		b.WriteString(strings.Repeat("<p>x", 60*r.IntN(2)))
		src := b.String()
		if seed == 0 {
			// An end tag leaves a format active past eight blocks open in it.
			src = "<b"
			for i := range 100 {
				src += fmt.Sprintf(" a%d", i)
			}
			src += ">" + strings.Repeat("<div>", 8) + "</b></div>" + strings.Repeat("<p>x", 2000)
		}
		doc, err := dom.Parse(strings.NewReader(src))
		if err != nil {
			continue // nested past the parser
		}
		made := int64(-4 * parsedNodeCost) // the document, html, head and body
		walk(doc, func(n *dom.Node) bool {
			made += parsedNodeCost + int64(len(n.Attr))*parsedAttrCost
			return true
		})
		if cost := parsedCost(src, 1<<40); cost < made {
			t.Fatalf("seed %d: %d bytes counted, the tree takes %d:\n%s", seed, cost, made, src)
		}
	}
}
