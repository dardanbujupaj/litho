package html

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// drawSVGPage draws the first page of src, w by h pixels.
func drawSVGPage(t *testing.T, src string, w, h float64) image.Image {
	t.Helper()
	doc := conv(t, src, Options{PageWidth: w * 0.75, PageHeight: h * 0.75})
	var b bytes.Buffer
	if err := typeset.Write(context.Background(), doc, &b, typeset.Options{}); err != nil {
		t.Fatal(err)
	}
	if RenderPDF == nil {
		t.Fatal("no PDF renderer installed")
	}
	img, err := RenderPDF(b.Bytes(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// paintedAt names the colour of img at (x, y): one of the colours the tests
// below draw in.
func paintedAt(img image.Image, x, y int) string {
	c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	for name, want := range map[string]color.NRGBA{
		"white": {R: 255, G: 255, B: 255, A: 255}, "lime": {G: 255, A: 255}, "red": {R: 255, A: 255}, "blue": {B: 255, A: 255}, "black": {A: 255},
	} {
		if absDiff(c.R, want.R) <= 3 && absDiff(c.G, want.G) <= 3 && absDiff(c.B, want.B) <= 3 {
			return name
		}
	}
	return fmt.Sprint(c)
}

// TestDraw_InlineSVGStyledAsHTML draws an inline SVG of 20 by 20 pixels whose
// rect covers it, styled by the document around it.
func TestDraw_InlineSVGStyledAsHTML(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ css, div, svg, rect, want string }{
		"variable of the root":         {":root{--c:lime} rect{fill:var(--c)}", "", "", "", "lime"},
		"variable in an attribute":     {":root{--c:lime}", "", "", `fill="var(--c)"`, "lime"},
		"variable of a container":      {".b{--c:lime} rect{fill:var(--c)}", "", "", "", "lime"},
		"no variable":                  {"rect{fill:var(--c)}", "", "", "", "black"},
		"media":                        {"@media print{rect{fill:lime}} @media screen{rect{fill:red}}", "", "", "", "lime"},
		"layers":                       {"@layer a,b;@layer b{rect{fill:lime}} @layer a{rect{fill:red}}", "", "", "", "lime"},
		"supports":                     {"@supports (stroke-width:1px){rect{fill:lime}}", "", "", "", "lime"},
		"nesting":                      {".b{fill:red; & rect{fill:lime}}", "", "", "", "lime"},
		"fill of a container":          {"", `style="fill:lime"`, "", "", "lime"},
		"fill of a container's rule":   {".b{fill:lime}", "", "", "", "lime"},
		"fill of the body":             {"body{fill:lime}", "", "", "", "lime"},
		"currentColor":                 {".b{color:lime} svg{fill:currentColor}", "", "", "", "lime"},
		"stroke of a container":        {".b{stroke:lime;stroke-width:2.5rem} rect{fill:none}", "", "", "", "lime"},
		"rem and calc":                 {"rect{fill:lime;width:calc(1rem + 4px);height:1.25rem}", "", "", `width="1" height="1"`, "lime"},
		"transform":                    {"rect{fill:lime;transform:translate(-50%,0)}", "", "", `x="10"`, "lime"},
		"visibility of a container":    {".b{visibility:hidden} rect{fill:red}", "", "", "", "white"},
		"opacity of the svg once":      {"svg{opacity:0;fill:red}", "", "", "", "white"},
		"no color without a drawing's": {".b{fill:red}", "", `fill="lime"`, "", "lime"},
	} {
		img := drawSVGPage(t, `<!DOCTYPE html><style>@page{margin:0} body{margin:0} svg{display:block} `+tt.css+`</style><div class="b" `+tt.div+`><svg width="20" height="20" `+tt.svg+`><rect `+tt.rect+` width="20" height="20"/></svg></div>`, 40, 40)
		if got := paintedAt(img, 14, 14); got != tt.want {
			t.Errorf("%s: the rect is %s, want %s", name, got, tt.want)
		}
	}
}

// TestDraw_SVGStylesTheBoxOnce checks that the svg element's own box alone
// takes the properties of a box, and that a font size in em is of the element
// around it.
func TestDraw_SVGStylesTheBoxOnce(t *testing.T) {
	t.Parallel()
	img := drawSVGPage(t, `<!DOCTYPE html><style>@page{margin:0} body{margin:0;font-size:10px} svg{display:block;opacity:.5;font-size:2em} rect{width:1em;height:1em}</style><svg width="40" height="40"><rect/></svg>`, 40, 40)
	if c := color.NRGBAModel.Convert(img.At(10, 10)).(color.NRGBA); absDiff(c.R, 127) > 2 {
		t.Errorf("black at half opacity is %v", c)
	}
	if got := paintedAt(img, 25, 25); got != "white" {
		t.Errorf("a rect of 1em, 20 pixels, is %s at 25 pixels", got)
	}
}

// TestDraw_SVGImageKeepsItsOwnStyles checks that an SVG image takes its own
// custom properties and none of the page's styles.
func TestDraw_SVGImageKeepsItsOwnStyles(t *testing.T) {
	t.Parallel()
	const img = `data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='40' height='20'%3E%3Cstyle%3E:root{--c:lime} .a{fill:var(--c)} .b{fill:var(--p,blue)}%3C/style%3E%3Crect class='a' width='20' height='20'/%3E%3Crect class='b' x='20' width='20' height='20'/%3E%3C/svg%3E`
	page := drawSVGPage(t, `<!DOCTYPE html><style>@page{margin:0} body{margin:0;fill:red} :root{--c:red;--p:red} .a,.b{fill:red} img{display:block} div{width:40px;height:20px;background:url("`+img+`")}</style><img src="`+img+`"><div></div>`, 40, 40)
	for _, y := range []int{10, 30} {
		if a, b := paintedAt(page, 10, y), paintedAt(page, 30, y); a != "lime" || b != "blue" {
			t.Errorf("the image at %d is %s and %s, want lime and blue", y, a, b)
		}
	}
}

// TestConvert_IconsUnderALargeStyleSheet checks that hundreds of inline icons
// under a style sheet of thousands of rules match the rules that can apply to
// them alone, and share what each keeps of the sheet.
func TestConvert_IconsUnderALargeStyleSheet(t *testing.T) {
	var css strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&css, ".c%d{color:red;width:%dpx}", i, i)
	}
	src := `<!DOCTYPE html><style>` + css.String() + `.i{fill:lime}</style>` + strings.Repeat(`<svg class="i" width="10" height="10"><path d="M0 0h9v9z"/><path d="M0 0h9v9z"/></svg>`, 500)
	fonts := testFonts(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Convert(context.Background(), strings.NewReader(src), fonts, Options{}); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 96<<20 {
		t.Errorf("%d MiB allocated", got>>20)
	}
}
