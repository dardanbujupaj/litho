package pptx

import (
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
)

// decoration returns a shape of a master named name, filled as fill says,
// its attributes attrs and its link link.
func decoration(name, attrs, link, fill string) string {
	return fmt.Sprintf(`<p:sp%s><p:nvSpPr><p:cNvPr id="7" name="%s">%s</p:cNvPr><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="914400" cy="914400"/></a:xfrm>%s</p:spPr></p:sp>`, attrs, name, link, fill)
}

// TestShapesUnder checks that the slides of a master hold its shapes once,
// read once, but for the ones that depend on the slide: the slides that map
// the theme's colors another way take their own, and so do all of them when
// a shape is filled with the slide's background or jumps from the slide.
func TestShapesUnder(t *testing.T) {
	const accent = `<a:solidFill><a:schemeClr val="accent1"/></a:solidFill>`
	const override = `<p:clrMapOvr><a:overrideClrMapping bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent2" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/></p:clrMapOvr>`
	background := func(rgb string) string {
		return `<p:bg><p:bgPr><a:solidFill><a:srgbClr val="` + rgb + `"/></a:solidFill><a:effectLst/></p:bgPr></p:bg>`
	}
	deck := func(tree string) []*slides.Slide {
		t.Helper()
		doc, _ := readDeck(t, testDeck{masterTree: tree, slides: []testSlide{
			{bg: background("112233")}, {bg: background("445566")}, {bg: background("112233"), after: override},
		}})
		if len(doc.Slides) != 3 {
			t.Fatalf("%d slides, want 3", len(doc.Slides))
		}
		return doc.Slides
	}

	s := deck(decoration("band", "", "", accent))
	if s[0].Shapes[0] != s[1].Shapes[0] {
		t.Error("two slides that take their master's shapes alike do not share them")
	}
	if a, b := s[0].Shapes[0].Fill.Color, s[2].Shapes[0].Fill.Color; a == b {
		t.Errorf("a slide that maps accent1 to accent2 takes %v, the color of the others", b)
	}

	s = deck(decoration("band", ` useBgFill="1"`, "", ""))
	if a, b := s[0].Shapes[0].Fill.Color, s[1].Shapes[0].Fill.Color; a == b {
		t.Errorf("a shape filled with the background is %v on two slides of two backgrounds", a)
	}

	s = deck(decoration("next", "", `<a:hlinkClick r:id="" action="ppaction://hlinkshowjump?jump=nextslide"/>`, accent))
	if a, b := s[0].Shapes[0].Jump, s[1].Shapes[0].Jump; a != 2 || b != 3 {
		t.Errorf("a jump to the next slide leads to slides %d and %d, want 2 and 3", a, b)
	}
}
