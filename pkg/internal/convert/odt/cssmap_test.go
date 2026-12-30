package odt

import (
	"slices"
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

// A background picture's transparency is not drawn, which is reported.
func TestBackgroundImage_OpacityReported(t *testing.T) {
	for opacity, want := range map[string][]string{
		"40%":  {"a transparent background picture is drawn opaque"},
		"100%": nil,
	} {
		_, b := backgroundOf(t, `draw:opacity="`+opacity+`"`)
		if got := warnedMessages(b); !slices.Equal(got, want) {
			t.Errorf("%s: warnings %q, want %q", opacity, got, want)
		}
	}
}

// A tab stop's leader or alignment character the layout does not draw is
// reported.
func TestTabStops_UndrawnReported(t *testing.T) {
	for attrs, want := range map[string][]string{
		`style:leader-style="wave"`:        {"a wavy tab leader is not drawn"},
		`style:type="char" style:char=":"`: {"a tab stop aligning on a character other than . and , aligns on the decimal separator"},
		`style:type="char" style:char=","`: nil,
	} {
		auto := `<style:style style:name="T" style:family="paragraph"><style:paragraph-properties><style:tab-stops>` +
			`<style:tab-stop style:position="3cm" ` + attrs + `/></style:tab-stops></style:paragraph-properties></style:style>`
		b := newTestBuilder(t, doc{contentAuto: auto})
		_, p := b.paraStyle("T")
		b.tabStops(p.tabs, 0)
		if got := warnedMessages(b); !slices.Equal(got, want) {
			t.Errorf("%s: warnings %q, want %q", attrs, got, want)
		}
	}
}
