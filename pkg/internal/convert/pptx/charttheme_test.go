package pptx

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// themedChart returns the chart of a slide whose master's theme is not the
// presentation's own, the slide's colour mapping override after its shapes;
// override is the c:clrMapOvr of the chart. ex puts an Office 2016 chart on
// the slide.
func themedChart(t *testing.T, after, override string, ex bool) *chart.Chart {
	t.Helper()
	const c = `xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart"`
	uri, ref := "http://schemas.openxmlformats.org/drawingml/2006/chart", `<c:chart `+c+` r:id="rIdC"/>`
	text := `<a:p><a:r><a:t>Title</a:t></a:r></a:p>`
	part := `<c:chartSpace ` + c + ` ` + nsDecl + `>` + override + `<c:chart><c:title><c:tx><c:rich>` + text + `</c:rich></c:tx></c:title><c:plotArea><c:barChart><c:barDir val="col"/>` +
		`<c:ser><c:idx val="0"/><c:val><c:numLit><c:ptCount val="1"/><c:pt idx="0"><c:v>1</c:v></c:pt></c:numLit></c:val></c:ser></c:barChart></c:plotArea></c:chart></c:chartSpace>`
	if ex {
		const cx = `xmlns:cx="http://schemas.microsoft.com/office/drawing/2014/chartex"`
		uri, ref = uriChartEx, `<cx:chart `+cx+` r:id="rIdC"/>`
		part = `<cx:chartSpace ` + cx + ` ` + nsDecl + `><cx:chartData><cx:data id="0"><cx:numDim type="val"><cx:lvl ptCount="1"><cx:pt idx="0">1</cx:pt></cx:lvl></cx:numDim></cx:data></cx:chartData>` +
			`<cx:chart><cx:title><cx:tx><cx:rich>` + text + `</cx:rich></cx:tx></cx:title><cx:plotArea><cx:plotAreaRegion><cx:series layoutId="waterfall"><cx:dataId val="0"/></cx:series></cx:plotAreaRegion></cx:plotArea></cx:chart></cx:chartSpace>`
	}
	frame := `<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="6" name="Chart 1"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></p:xfrm>` +
		`<a:graphic><a:graphicData uri="` + uri + `">` + ref + `</a:graphicData></a:graphic></p:graphicFrame>`
	files := deckFiles(testDeck{
		slides: []testSlide{{tree: frame, after: after, rels: `<Relationship Id="rIdC" Type="` + tRelChart + `" Target="../charts/chart1.xml"/>`}},
		parts: map[string]string{
			"ppt/charts/chart1.xml": part,
			"ppt/theme/theme2.xml":  strings.NewReplacer("4F81BD", "00FF00").Replace(testTheme),
		},
	})
	const rels = "ppt/_rels/presentation.xml.rels"
	files[rels] = strings.Replace(files[rels], "theme/theme1.xml", "theme/theme2.xml", 1)
	s := shapeNamed(loadFiles(t, files).Slides[0].Shapes, "Chart 1")
	if s == nil || s.Chart == nil || s.Chart.Title == nil || len(s.Chart.Palette) == 0 {
		t.Fatalf("chart %+v", s)
	}
	return s.Chart
}

// TestChart_ThemeOfTheSlide colours a chart by the theme of the slide's
// master, not the presentation's own, under the slide's colour mapping, else
// the chart's.
func TestChart_ThemeOfTheSlide(t *testing.T) {
	t.Parallel()
	const maps = ` bg1="dk1" tx1="lt1" bg2="dk2" tx2="lt2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`
	dark := `<p:clrMapOvr><a:overrideClrMapping` + maps + `</p:clrMapOvr>`
	light := strings.NewReplacer("dk", "lt", "lt", "dk").Replace(`<c:clrMapOvr` + maps)
	black, white := typeset.Black, typeset.Color{R: 1, G: 1, B: 1, A: 1}
	accent := typeset.Color{R: 0x4f / 255.0, G: 0x81 / 255.0, B: 0xbd / 255.0, A: 1}
	for name, tc := range map[string]struct {
		after, override string
		ex              bool
		text            typeset.Color
	}{
		"light slide":              {text: black},
		"dark slide":               {after: dark, text: white},
		"dark slide, light chart":  {after: dark, override: light, text: black},
		"dark chart":               {override: `<c:clrMapOvr` + maps, text: white},
		"Office 2016, light slide": {ex: true, text: black},
		"Office 2016, dark slide":  {ex: true, after: dark, text: white},
	} {
		c := themedChart(t, tc.after, tc.override, tc.ex)
		if got := c.Palette[0]; got != accent {
			t.Errorf("%s: first series colour %v, want the accent of the slide's theme %v", name, got, accent)
		}
		if got := c.Title.Style.Color; got != tc.text {
			t.Errorf("%s: title colour %v, want %v", name, got, tc.text)
		}
	}
}
