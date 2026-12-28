package css

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestSubstituteDecl_SharedByTheElementsOfOneSet checks that a declaration
// holding var() is substituted once for the elements that take the same custom
// properties, so a long value costs its elements nothing, and that elements
// of other properties, or a value that depends on the element, get their own.
func TestSubstituteDecl_SharedByTheElementsOfOneSet(t *testing.T) {
	t.Parallel()
	const elements = 400
	src := `:root { --size: 20px;` + "--long: " + strings.Repeat("x ", 20_000) + `}
		p { font-size: var(--size); color: var(--long); line-height: attr(data-n type(<length>)) }
		.own { --size: 40px }
		li { text-indent: calc(sibling-index() * var(--one, 4px)); letter-spacing: if(style(--size: 40px): 4px; else: 8px) }`
	doc := parseHTML(t, `<div>`+strings.Repeat(`<p data-n="10px">a</p>`, elements)+`<p data-n="20px" id="b">b</p></div>`+
		`<div class="own"><p id="c">c</p></div><p id="d">d</p><ol><li id="e"></li><li id="f"></li></ol><ol class="own"><li id="g"></li></ol>`)
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	r := NewResolver(a4, []Sheet{{Sheet: mustParse(t, src), Origin: Author}})
	c, err := r.Compute(ctx, doc, ComputeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	of := func(id string) *Style { return c.Style(byID(doc, id)) }
	if a, b := of("b"), of("c"); a.FontSize != 15 || b.FontSize != 30 || of("d").FontSize != 15 {
		t.Errorf("font sizes %v, %v and %v, want 15, 30 and 15", a.FontSize, b.FontSize, of("d").FontSize)
	}
	if a, b := c.Style(byID(doc, "b").PrevSibling).LineHeight, of("b").LineHeight; a == b {
		t.Errorf("the line heights attr() gives are both %+v", a)
	}
	if e, f := of("e").TextIndent, of("f").TextIndent; e == f {
		t.Errorf("the indents sibling-index() gives are both %+v", e)
	}
	if e, g := of("e").LetterSpacing, of("g").LetterSpacing; e == g {
		t.Errorf("the spacings if() gives are both %+v", e)
	}
	if held := mem.Peak(); held > 64<<20 {
		t.Errorf("a peak of %d bytes", held)
	}
}

// TestSubstituteDecl_KeepsWhatItGave checks that a declaration read again under
// the same custom properties gives what it gave, that another set starts again,
// and that what is kept stays under its bound and is given back.
func TestSubstituteDecl_KeepsWhatItGave(t *testing.T) {
	t.Parallel()
	_, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	cs := &computeState{r: NewResolver(a4, nil), m: newMatcher("", 0, false, nil), mem: mem}
	decl := func(n int) *Declaration {
		return &Declaration{Property: "color", pending: []token{{typ: tFunction, value: "var", children: []token{{typ: tIdent, value: "--v"}}}}, base: strings.Repeat("x", n)}
	}
	vars := map[string][]token{"--v": {{typ: tIdent, value: "red"}}}
	d := decl(0)
	a, b := cs.substituteDecl(d, vars), cs.substituteDecl(d, vars)
	if len(a) != 1 || &a[0] != &b[0] {
		t.Errorf("read twice: %+v and %+v", a, b)
	}
	other := map[string][]token{"--v": {{typ: tIdent, value: "blue"}}}
	if c := cs.substituteDecl(d, other); len(c) != 1 || c[0].v == a[0].v {
		t.Errorf("the other set gives %+v, the first %+v", c, a)
	}
	long := map[string][]token{"--v": make([]token, 10_000)}
	for i := range 40 {
		cs.substituteDecl(decl(i), long)
		if held := mem.Held(); held > maxExpandedBytes || held != cs.expandedBytes {
			t.Fatalf("%d bytes charged, %d held", held, cs.expandedBytes)
		}
	}
	if cs.forgetExpanded(); mem.Held() != 0 {
		t.Errorf("%d bytes are not given back", mem.Held())
	}
}
