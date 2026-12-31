package docx

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestBuild_GradientsOfManyStops checks that the gradients of a DrawingML
// shape, a VML shape and a run's text keep every stop a shading holds, that one
// of more is drawn with a warning when they all show, and without one, in the
// colors they show, when they lie on one line.
func TestBuild_GradientsOfManyStops(t *testing.T) {
	list := func(n int, stop func(at int, color string) string) string {
		var b strings.Builder
		for i := range n {
			color := "FF0000"
			if n%2 == 1 && i%2 == 1 {
				color = "0000FF"
			}
			b.WriteString(stop(i*100000/(n-1), color))
		}
		return b.String()
	}
	for name, doc := range map[string]func(n int) string{
		"DrawingML": func(n int) string {
			return `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="1" name="a"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp><wps:spPr><a:prstGeom prst="ellipse"/><a:gradFill><a:gsLst>` +
				list(n, func(at int, color string) string {
					return fmt.Sprintf(`<a:gs pos="%d"><a:srgbClr val="%s"/></a:gs>`, at, color)
				}) +
				`</a:gsLst></a:gradFill></wps:spPr><wps:bodyPr/></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
		},
		"VML": func(n int) string {
			return `<w:p><w:r><w:pict><v:oval style="width:100pt;height:50pt" fillcolor="red" stroked="f"><v:fill type="gradient" color2="blue" colors="` +
				list(n, func(at int, color string) string { return fmt.Sprintf("%g #%s;", float64(at)/100000, color) }) + `"/></v:oval></w:pict></w:r></w:p>`
		},
		"text": func(n int) string {
			return `<w:p><w:r><w:rPr xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w14:textFill><w14:gradFill><w14:gsLst>` +
				list(n, func(at int, color string) string {
					return fmt.Sprintf(`<w14:gs w14:pos="%d"><w14:srgbClr w14:val="%s"/></w14:gs>`, at, color)
				}) +
				`</w14:gsLst></w14:gradFill></w14:textFill></w:rPr><w:t>filled</w:t></w:r></w:p>`
		},
	} {
		// An even number of stops is of one color, an odd one of two in turn.
		for n, want := range map[int]int{typeset.MaxShadingStops: typeset.MaxShadingStops, typeset.MaxShadingStops + 1: typeset.MaxShadingStops, typeset.MaxShadingStops + 2: 3} {
			res := convertBytes(t, docx(t, doc(n), nil), office.Options{})
			stops := 0
			for _, p := range filledPaths(res.Pages[0].Content) {
				if p.Fill.Shading != nil {
					stops = max(stops, len(p.Fill.Shading.Stops))
				}
			}
			if stops != want {
				t.Errorf("%s, %d stops: a shading of %d, want %d", name, n, stops, want)
			}
			warned := slices.ContainsFunc(res.Warnings, func(w typeset.Warning) bool {
				return w.Code == warn.LimitReached && w.Message == typeset.SampledStops
			})
			if warned != (n == typeset.MaxShadingStops+1) {
				t.Errorf("%s, %d stops: warnings %v", name, n, res.Warnings)
			}
		}
	}
}
