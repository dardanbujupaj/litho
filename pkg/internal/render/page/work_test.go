package page

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	goimage "image"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// workFixture runs what kind names on a page of 200 by 200 pixels, 1<<levels
// times: a form paints the next twice, and the last one paints it.
func workFixture(kind string, levels int) fixture {
	const box = "[0 0 200 200]"
	form := func(attrs, resources, data string) string {
		return stream("/Type /XObject /Subtype /Form /BBox "+box+" "+attrs+" /Resources << "+resources+" >>", data)
	}
	const (
		page   = "0 g 0 0 200 200 re f"
		clip   = "0 0 m 200 0 l 200 200 l 100 201 l 0 200 l h W n " // no rectangle
		group  = "/Group << /S /Transparency /CS /DeviceGray >>"
		image  = "/Type /XObject /Subtype /Image /ColorSpace /DeviceGray /BitsPerComponent 8 "
		tiling = "/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /Resources << >> "
	)
	own := 6 + levels // the object of what the last form names
	name := func(category string) string { return fmt.Sprintf("/%s << /X %d 0 R >> ", category, own) }
	var resources, content, obj, extra string
	switch kind {
	case "path":
		content = page
	case "blend mode":
		resources, content = "/ExtGState << /G << /BM /Multiply >> >>", "/G gs "+page
	case "group":
		resources, content, obj = "/ExtGState << /G << /ca .5 >> >> "+name("XObject"), "/G gs /X Do", form("/Group << /S /Transparency >>", "", page)
	case "soft mask":
		// Each painting moves the mask, which makes it a mask of its own.
		resources, content = fmt.Sprintf("/ExtGState << /G << /SMask << /S /Luminosity /G %d 0 R >> >> >>", own), "/G gs 0 g 0 0 1 1 re f"
		obj = form(group, "", page)
	case "image":
		resources, content, obj = name("XObject"), "q 200 0 0 200 0 0 cm /X Do Q", stream(image+"/Width 1 /Height 1", "\x80")
	case "blended image":
		resources, content = "/ExtGState << /G << /BM /Multiply >> >> "+name("XObject"), "/G gs q 200 0 0 200 0 0 cm /X Do Q"
		obj = stream(image+"/Width 1 /Height 1", "\x80")
	case "image samples":
		resources, content, obj = name("XObject"), "/X Do", stream(image+"/Width 200 /Height 200", strings.Repeat("\x80", 40000))
	case "bits", "coded samples", "converted samples":
		var data bytes.Buffer
		attrs := "/ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /FlateDecode"
		switch kind {
		case "bits":
			w := zlib.NewWriter(&data)
			_, _ = w.Write(make([]byte, 5000)) // a write into a buffer
			_ = w.Close()
		case "coded samples":
			attrs = "/ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode"
			_ = jpeg.Encode(&data, goimage.NewGray(goimage.Rect(0, 0, 200, 200)), nil)
		case "converted samples":
			attrs = "/ColorSpace /DeviceCMYK /BitsPerComponent 8"
			data.Write(make([]byte, 160000))
		}
		resources, content, obj = name("XObject"), "/X Do", stream("/Type /XObject /Subtype /Image /Width 200 /Height 200 "+attrs, data.String())
	case "stencil samples":
		resources, content, obj = name("XObject"), "/X Do", stream("/Type /XObject /Subtype /Image /ImageMask true /Width 200 /Height 200", strings.Repeat("\x80", 5000))
	case "soft mask samples", "mask samples":
		key := map[string]string{"soft mask samples": "/SMask", "mask samples": "/Mask"}[kind]
		resources, content = name("XObject"), "/X Do"
		obj = stream(fmt.Sprintf("%s/Width 1 /Height 1 %s %d 0 R", image, key, own+1), "\x80")
		extra = stream(image+"/Width 200 /Height 200", strings.Repeat("\x80", 40000))
		if kind == "mask samples" {
			extra = stream("/Type /XObject /Subtype /Image /ImageMask true /Width 200 /Height 200", strings.Repeat("\x80", 5000))
		}
	case "stencil in a pattern", "clipped stencil in a pattern":
		resources = fmt.Sprintf("/Pattern << /P %d 0 R >> %s", own+1, name("XObject"))
		content, obj = "/Pattern cs /P scn q 200 0 0 200 0 0 cm /X Do Q", stream("/Type /XObject /Subtype /Image /ImageMask true /Width 1 /Height 1", "\x00")
		if kind != "stencil in a pattern" {
			content = clip + content
		}
		extra = stream(tiling+"/BBox [0 0 5 5] /XStep 5 /YStep 5", "0 g 0 0 1 1 re f")
	case "ink image":
		resources, content = "/ExtGState << /G << /ca .5 >> >> "+name("XObject"), "/G gs /X Do"
		obj = form("/Group << /S /Transparency /I true /CS /DeviceCMYK >>", fmt.Sprintf("/XObject << /I %d 0 R >>", own+1), "q 200 0 0 200 0 0 cm /I Do Q")
		extra = stream("/Type /XObject /Subtype /Image /ColorSpace /DeviceCMYK /BitsPerComponent 8 /Width 1 /Height 1", "\x80\x80\x80\x80")
	case "clipped image":
		resources, obj = name("XObject"), stream(image+"/Width 1 /Height 1", "\x80")
		content = clip + "q 200 0 0 200 0 0 cm /X Do Q"
	case "shading", "clipped shading", "function shading", "shading pattern":
		sh := "/ShadingType 2 /Coords [0 0 200 0] /Function << /FunctionType 2 /Domain [0 1] /N 1 /C0 [1 0 0] /C1 [0 0 1] >>"
		if kind == "function shading" || kind == "shading pattern" {
			sh = fmt.Sprintf("/ShadingType 1 /Domain [0 200 0 200] /Function %d 0 R", own)
			obj = stream("/FunctionType 4 /Domain [0 200 0 200] /Range [0 1 0 1 0 1]", "{ 200 div exch 200 div 0 }")
		}
		resources, content = "/Shading << /S << /ColorSpace /DeviceRGB "+sh+" >> >>", "/S sh"
		if kind == "clipped shading" {
			content = "0 0 m 200 200 l 199 200 l h W n " + content // a line across the page
		}
		if kind == "shading pattern" {
			resources = "/Pattern << /S << /PatternType 2 /Shading << /ColorSpace /DeviceRGB " + sh + " >> >> >>"
			content = "/Pattern cs /S scn 0 0 200 200 re f"
		}
	case "mesh":
		// Two triangles over half the page each.
		resources, content = name("Shading"), "/X sh"
		obj = stream("/ShadingType 4 /ColorSpace /DeviceGray /BitsPerCoordinate 8 /BitsPerComponent 8 /BitsPerFlag 8 /Decode [0 200 0 200 0 1]",
			strings.Repeat("\x00\x00\x00\xff\x00\xff\x00\xff\x00\x00\xff\xff", 2))
	case "tile":
		resources, content, obj = name("Pattern"), "/Pattern cs /X scn 0 0 200 200 re f", stream(tiling+"/BBox [0 0 5 5] /XStep 5 /YStep 5", "0 g 0 0 1 1 re f")
	case "pattern cell":
		resources, content, obj = name("Pattern"), "/Pattern cs /X scn 0 0 200 200 re f", stream(tiling+"/BBox "+box+" /XStep 200 /YStep 200", page)
	case "overlapping cells":
		resources, content, obj = name("Pattern"), "/Pattern cs /X scn 0 0 200 200 re f", stream(strings.Replace(tiling, "/Resources << >>", "", 1)+"/BBox "+box+" /XStep 1 /YStep 1", page)
	case "clip":
		content = clip + page
	case "text":
		resources, content, obj = name("Font"), "BT /X 1 Tf ("+strings.Repeat(" ", 1000)+") Tj ET", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
	case "knocked-out text":
		// Two glyphs of a missing font, whose boxes take most of the page.
		resources, content = "/ExtGState << /G << /ca .5 >> >> "+name("Font"), "/G gs BT /X 200 Tf (aa) Tj ET"
		obj = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
	case "clips":
		// The ninth path rasterises those before it over the page.
		content = strings.Repeat(clip, 9)
	case "rows", "rows of a clip":
		// Two hundred lines from one side to the other, over a few columns.
		content = "0 0 m " + strings.Repeat("1 200 l 2 0 l ", 100) + "f"
		if kind == "rows of a clip" {
			content = strings.TrimSuffix(content, "f") + "W n " + page
		}
	case "dashes":
		content = "1 w [.001 .001] 0 d 0 100 m 200 100 l S"
	}
	f := fixture{page: "/MediaBox " + box + " /Resources << /XObject << /N 5 0 R >> >>", content: "/N Do"}
	for i := range levels {
		f.objs = append(f.objs, form("", fmt.Sprintf("/XObject << /N %d 0 R >>", 6+i), fmt.Sprintf("/N Do q 1 0 0 1 %g 0 cm /N Do Q", 0.01/float64(int(1)<<i))))
	}
	f.objs = append(f.objs, form("", resources, content))
	if obj != "" {
		f.objs = append(f.objs, obj, extra)
	}
	return f
}

// TestWorkCountsPixels checks that what an operator paints counts against the
// render's work as many times as it is painted: each kind of painting, repeated by
// forms that paint others twice, ends the render past what it takes, in
// thousandths of an operator a pixel of the page, and draws within half as much
// again.
func TestWorkCountsPixels(t *testing.T) {
	t.Parallel()
	const levels, pixels = 6, 200 * 200
	for kind, cost := range map[string]int64{
		"path":                         costFill,
		"blend mode":                   costFill + costPaint,
		"group":                        4*costClear + costFill + 2*costPaint,
		"soft mask":                    2*costClear + costFill + 2*costPaint,
		"image":                        costPaint,
		"blended image":                costClear + 2*costPaint,
		"knocked-out text":             costFill + costPaint + costClear,
		"clips":                        8 * costFill,
		"rows of a clip":               200*200*costCrossing/pixels + costFill,
		"dashes":                       4 * 200 * costCrossing / pixels,
		"image samples":                costFill,
		"bits":                         costClear,
		"coded samples":                costFill + costSample,
		"converted samples":            costFill + costSample,
		"stencil samples":              costFill,
		"shading":                      costPaint,
		"function shading":             costPaint + 24*costFill,
		"shading pattern":              costFill + costPaint + 24*costFill,
		"soft mask samples":            costFill,
		"mask samples":                 costFill,
		"stencil in a pattern":         costClear + costPaint + costFill,
		"clipped stencil in a pattern": costClear + costPaint + 2*costFill,
		"clipped shading":              2*costClear + costFill,
		"ink image":                    2 * 2 * costPaint,
		"clipped image":                costFill + costPaint,
		"overlapping cells":            3*costFill + costPaint,
		"mesh":                         3*costFill + 3*costFill/2, // its triangles colour half the page
		"tile":                         2 * costFill,
		"pattern cell":                 3*costFill + costClear,
		"clip":                         2 * costFill,
		"text":                         1000 * costOperator / pixels,
		"rows":                         200 * 200 * costCrossing / pixels,
	} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			doc, pg := open(t, workFixture(kind, levels).bytes(), models.Limits{})
			takes := int64(1<<levels) * pixels * cost / costOperator
			_, _, err := Render(context.Background(), doc, pg, Options{DPI: 72, operators: takes})
			if !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrTooMuchWork) || limits.Field(err) != "MaxRenderPixels" {
				t.Errorf("within %d operators: %v, want ErrTooMuchWork", takes, err)
			}
			if _, report, err := Render(context.Background(), doc, pg, Options{DPI: 72, operators: takes + takes/2 + 5000}); err != nil || report.Unsupported[Skipped] != 0 {
				t.Errorf("within half as much again: %v, %v", err, report.Unsupported)
			}
		})
	}
}

// TestSmallClipBoundsPainting checks that an image and a shading under a small
// clipping path take the work of its pixels, not that of the page's.
func TestSmallClipBoundsPainting(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"image", "shading"} {
		f := workFixture(kind, 6)
		f.content = "0 0 m 2 0 l 1 2 l h W n " + f.content
		doc, pg := open(t, f.bytes(), models.Limits{})
		if _, _, err := Render(context.Background(), doc, pg, Options{DPI: 72, operators: 1500}); err != nil {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

// TestWorkEndsWithinAString checks that the work ends a render at the glyph that
// passes it, not at the next operator, which one long string never reaches.
func TestWorkEndsWithinAString(t *testing.T) {
	t.Parallel()
	doc, pg := open(t, fixture{
		page:    "/MediaBox [0 0 200 200] /Resources << /Font << /F 5 0 R >> >>",
		content: "BT /F 1 Tf (" + strings.Repeat(" ", 1000) + ") Tj",
		objs:    []string{"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"},
	}.bytes(), models.Limits{})
	if _, _, err := Render(context.Background(), doc, pg, Options{DPI: 72, operators: 500}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a string of 1000 glyphs within 500 operators: %v, want ErrTooLarge", err)
	}
}

// TestRendersOfOneCountShareTheirWork ends the render that takes the work counted
// with it ([Options.Spent]) past what one may, and none of those before it.
func TestRendersOfOneCountShareTheirWork(t *testing.T) {
	t.Parallel()
	doc, pg := open(t, fixture{
		page:    "/MediaBox [0 0 200 200] /Resources << /Font << /F 5 0 R >> >>",
		content: "BT /F 1 Tf (" + strings.Repeat(" ", 1000) + ") Tj",
		objs:    []string{"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"},
	}.bytes(), models.Limits{})
	var spent int64
	for n := range 4 {
		_, _, err := Render(context.Background(), doc, pg, Options{DPI: 72, operators: 5500, Spent: &spent})
		if past := n == 3; past != errors.Is(err, ErrTooMuchWork) {
			t.Errorf("render %d of 1000 glyphs within 5500 operators in all: %v", n+1, err)
		}
	}
}

// TestRendersOfOneCountCountTheirPage checks that each render counted with others
// counts the pixels of its raster and the bytes of the page's content, when no
// operator does.
func TestRendersOfOneCountCountTheirPage(t *testing.T) {
	t.Parallel()
	const read = 50_000
	doc, pg := open(t, fixture{page: "/MediaBox [0 0 200 200]", content: strings.Repeat(" ", read)}.bytes(), models.Limits{})
	var spent int64
	for n := range int64(3) {
		if _, _, err := Render(context.Background(), doc, pg, Options{DPI: 72, Spent: &spent}); err != nil {
			t.Fatal(err)
		}
		if want := (n + 1) * (200*200*costPaint + read*costFill); spent < want || spent > want+want/100 {
			t.Errorf("%d renders counted %d, want about %d", n+1, spent, want)
		}
	}
}

// TestWorkFollowsThePixelBudget checks that a caller that raises the render pixel
// budget raises the work with it, and that one that lowers it keeps the default.
func TestWorkFollowsThePixelBudget(t *testing.T) {
	t.Parallel()
	const most = costOperator * maxRenderOperators
	for budget, want := range map[int64]int64{
		10_000:                            most,
		limits.DefaultMaxRenderPixels:     most,
		3 * limits.DefaultMaxRenderPixels: 3 * most,
	} {
		if got := newWork(maxRenderOperators, budget).limit; got > want || got < want-want/1000 {
			t.Errorf("a budget of %d pixels: %d, want %d", budget, got, want)
		}
	}
}
