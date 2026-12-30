package odt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// warnedMessages returns the messages of b's warnings, in order.
func warnedMessages(b *builder) []string {
	var out []string
	for _, w := range b.warnings {
		out = append(out, w.Message)
	}
	return out
}

// backgroundOf returns the background a paragraph's style:background-image
// of the attributes attrs gives, and the builder that read it.
func backgroundOf(t *testing.T, attrs string) (*css.Style, *builder) {
	t.Helper()
	auto := `<style:style style:name="B" style:family="paragraph"><style:paragraph-properties>` +
		`<style:background-image xlink:href="Pictures/p.png" ` + attrs + `/></style:paragraph-properties></style:style>`
	b := newTestBuilder(t, doc{contentAuto: auto})
	_, p := b.paraStyle("B")
	st := baseStyle()
	b.backgroundImage(st, p.bgImage)
	return st, b
}

// An axis style:position does not name is centred, whatever the order of
// its words.
func TestBackgroundImage_Position(t *testing.T) {
	for pos, want := range map[string][2]float64{
		"top center":   {0.5, 0},
		"center left":  {0, 0.5},
		"bottom right": {1, 1},
		"center":       {0.5, 0.5},
		"top":          {0.5, 0},
	} {
		st, _ := backgroundOf(t, `style:repeat="no-repeat" style:position="`+pos+`"`)
		if got := [2]float64{st.BackgroundPosition[0].Value, st.BackgroundPosition[1].Value}; got != want {
			t.Errorf("%s: at %v, want %v", pos, got, want)
		}
	}
}
