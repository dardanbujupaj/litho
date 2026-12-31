package odt

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestSpanText_ResolvesEachStyleOnce builds spans of a text style chained
// 64 deep in paragraphs of two paragraph styles: the chain is folded once
// for each paragraph style the spans sit in, not once a span, and each
// span still takes its paragraph's font size under the style's colour.
func TestSpanText_ResolvesEachStyleOnce(t *testing.T) {
	const depth, n = 64, 2_000
	var styles, body strings.Builder
	for i := range depth {
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf(` style:parent-style-name="T%d"`, i-1)
		}
		fmt.Fprintf(&styles, `<style:style style:name="T%d" style:family="text"%s><style:text-properties fo:color="#%02x0000"/></style:style>`, i, parent, i)
	}
	styles.WriteString(`<style:style style:name="P20" style:family="paragraph"><style:text-properties fo:font-size="20pt"/></style:style>` +
		`<style:style style:name="P30" style:family="paragraph"><style:text-properties fo:font-size="30pt"/></style:style>`)
	for i := range n / 10 {
		p := "P20"
		if i%2 == 1 {
			p = "P30"
		}
		fmt.Fprintf(&body, `<text:p text:style-name="%s">`, p)
		for j := range 10 {
			fmt.Fprintf(&body, `<text:span text:style-name="T%d">%s%d </text:span>`, depth-1, p, j)
		}
		body.WriteString(`</text:p>`)
	}
	b := newTestBuilder(t, doc{styles: styles.String(), body: body.String()})
	root, _ := b.document(odfBody(b))
	if b.err != nil {
		t.Fatal(b.err)
	}
	if b.spansResolved > 4 {
		t.Errorf("%d spans resolved their style %d times, want once a paragraph style", n, b.spansResolved)
	}
	sizes := map[string]float64{}
	colors := map[string]bool{}
	walkNodes(root, func(k *layout.Node) {
		if k.Kind == layout.Text && k.Style != nil {
			sizes[k.Text[:3]] = k.Style.FontSize
			colors[fmt.Sprint(k.Style.Color)] = true
		}
	})
	if sizes["P20"] != 20 || sizes["P30"] != 30 {
		t.Errorf("font sizes of the spans in P20 and P30: %v, %v; want 20 and 30", sizes["P20"], sizes["P30"])
	}
	if len(colors) != 1 {
		t.Errorf("span colours %v, want the style's one", colors)
	}
}

// Text whose white space stands is not copied, and text that collapses
// takes one buffer.
func TestCollapse(t *testing.T) {
	for _, c := range []struct {
		in, want string
		space    bool
		allocs   float64
	}{
		{"one two, three", "one two, three", true, 0},
		{" é after a word ", " é after a word ", false, 0},
		{" at the start", "at the start", true, 1},
		{"a\n\t b  c", "a b c", false, 1},
		{"", "", true, 0},
		{" \t\n", "", true, 1},
	} {
		var got string
		ws := wsState{space: c.space}
		if n := testing.AllocsPerRun(10, func() { ws.space = c.space; got = ws.collapse(c.in) }); n > c.allocs {
			t.Errorf("%q: %v allocations, want at most %v", c.in, n, c.allocs)
		}
		if got != c.want || ws.space != (c.space && c.in == "" || strings.HasSuffix(c.want, " ") || c.want == "" && c.space) {
			t.Errorf("%q: got %q, space %t", c.in, got, ws.space)
		}
	}
}

// The paragraphs of a document record their runs in one buffer, and one
// inside another in its own.
func TestParagraph_RunsBuffer(t *testing.T) {
	b := newTestBuilder(t, doc{body: strings.Repeat(`<text:p>a<text:span>b</text:span><text:note text:note-class="footnote"><text:note-citation>1</text:note-citation><text:note-body><text:p>n</text:p></text:note-body></text:note>c</text:p>`, 20)})
	b.document(odfBody(b))
	if b.err != nil {
		t.Fatal(b.err)
	}
	if n := len(b.freeRuns); n != 2 {
		t.Errorf("%d buffers for paragraphs nested two deep, want 2", n)
	}
	for _, runs := range b.freeRuns {
		if len(runs) != 0 || slices.ContainsFunc(runs[:cap(runs)], func(r scriptRun) bool { return r.node != nil || r.text != "" }) {
			t.Errorf("a free buffer still holds its paragraph's runs")
		}
	}
	b.giveRuns(make([]scriptRun, maxFreeRuns+1))
	if n := len(b.freeRuns); n != 2 {
		t.Errorf("a buffer past the bound was kept")
	}
}
