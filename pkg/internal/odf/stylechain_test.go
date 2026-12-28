package odf

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// chainedStyles returns the styles of a document whose paragraph styles s0 to
// s(n-1) each inherit from the one before, props giving what each sets.
func chainedStyles(t *testing.T, mem *limits.Budget, n int, props func(i int) string) *Styles {
	t.Helper()
	var b strings.Builder
	b.WriteString(`<office:document-styles ` + ns + `><office:styles>`)
	for i := range n {
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf(` style:parent-style-name="s%d"`, i-1)
		}
		fmt.Fprintf(&b, `<style:style style:name="s%d" style:family="paragraph"%s>%s</style:style>`, i, parent, props(i))
	}
	b.WriteString(`</office:styles></office:document-styles>`)
	content := `<office:document-content ` + ns + `><office:body><office:text/></office:body></office:document-content>`
	p, err := Open(context.Background(), zipOf(t, "mimetype", MimeText, "content.xml", content, "styles.xml", b.String()), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return NewStyles(mem, p)
}

// TestChain_LongChains inherits from every ancestor of a chain of thousands
// of styles, each of which ends a chain a few dozen styles long.
func TestChain_LongChains(t *testing.T) {
	t.Parallel()
	const n = 3_000
	s := chainedStyles(t, nil, n, func(i int) string {
		switch i {
		case 0:
			return `<style:paragraph-properties fo:margin-left="2in"><style:tab-stops/></style:paragraph-properties><style:text-properties fo:color="#ff0000"/>`
		case 1:
			return `<style:paragraph-properties fo:margin-right="3in" fo:margin-top="1in"/>`
		case 500:
			return `<style:paragraph-properties fo:margin-top="4in"/>`
		}
		return ``
	})
	longest := 0
	for i := range n {
		name := fmt.Sprintf("s%d", i)
		chain := s.Chain(ScopeContent, FamilyParagraph, name)
		longest = max(longest, len(chain))
		if chain[0].Name != "s0" || chain[len(chain)-1].Name != name {
			t.Fatalf("the chain of %s runs from %s to %s", name, chain[0].Name, chain[len(chain)-1].Name)
		}
		p := s.Resolve(ScopeContent, FamilyParagraph, name, ParagraphProps)
		right, top := "3in", "1in"
		if i == 0 {
			right, top = "", ""
		} else if i >= 500 {
			top = "4in"
		}
		if p.Get("fo:margin-left") != "2in" || p.Child("style:tab-stops") == nil || p.Get("fo:margin-right") != right || p.Get("fo:margin-top") != top {
			t.Fatalf("%s inherits %+v", name, p)
		}
	}
	if longest > 2*chainBlock+2 {
		t.Errorf("a chain of %d styles, want %d at most", longest, 2*chainBlock+2)
	}
	if got := s.Resolve(ScopeContent, FamilyParagraph, fmt.Sprintf("s%d", n-1), TextProps).Get("fo:color"); got != "#ff0000" {
		t.Errorf("color %q, want the first ancestor's", got)
	}
}

// TestChain_FoldsAsTheStylesApply folds properties that replace or scale one
// another as the styles of a long chain apply one by one.
func TestChain_FoldsAsTheStylesApply(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		far, near   string
		percentages bool
		want        map[string]string
	}{
		{"four sides over one", `fo:margin-left="1in"`, `fo:margin="2in"`, false, map[string]string{"fo:margin": "2in", "fo:margin-left": ""}},
		{"one side over four", `fo:margin="2in"`, `fo:margin-left="1in"`, false, map[string]string{"fo:margin": "2in", "fo:margin-left": "1in"}},
		{"a font by family over one by name", `style:font-name="A"`, `fo:font-family="B"`, false, map[string]string{"style:font-name": "", "fo:font-family": "B"}},
		{"a color over the automatic one", `style:use-window-font-color="true"`, `fo:color="#010203"`, false, map[string]string{"style:use-window-font-color": "", "fo:color": "#010203"}},
		{"a percentage of a length", `fo:font-size="20pt"`, `fo:font-size="50%"`, true, map[string]string{"fo:font-size": "10pt"}},
		{"a percentage of a percentage", `fo:font-size="50%"`, `fo:font-size="50%"`, true, map[string]string{"fo:font-size": "25%"}},
		{"a percentage the application ignores", `fo:font-size="20pt"`, `fo:font-size="50%"`, false, map[string]string{"fo:font-size": "20pt"}},
	} {
		s := chainedStyles(t, nil, 200, func(i int) string {
			switch i {
			case 1:
				return `<style:text-properties ` + tc.far + `/>`
			case 60:
				return `<style:text-properties ` + tc.near + `/>`
			}
			return ``
		})
		s.Percentages = tc.percentages
		p := s.Resolve(ScopeContent, FamilyParagraph, "s199", TextProps)
		for k, want := range tc.want {
			if got := p.Get(k); got != want {
				t.Errorf("%s: %s is %q, want %q", tc.name, k, got, want)
			}
		}
	}
}

// TestChain_ChargesTheFoldedStyles counts the attributes the folded ancestors
// hold against the memory budget.
func TestChain_ChargesTheFoldedStyles(t *testing.T) {
	t.Parallel()
	_, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	const n = 2_000
	s := chainedStyles(t, mem, n, func(i int) string {
		return fmt.Sprintf(`<style:text-properties fo:a%d="1" fo:b%d="1"/>`, i, i)
	})
	s.Chain(ScopeContent, FamilyParagraph, fmt.Sprintf("s%d", n-1))
	if limits.Field(mem.Err()) != "MaxConvertMemoryBytes" {
		t.Errorf("%d bytes held, error %v, want the budget's refusal", mem.Held(), mem.Err())
	}
}
