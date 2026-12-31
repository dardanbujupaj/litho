package page

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"maps"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// tilePattern writes a tiling pattern stream with extra dictionary entries.
func tilePattern(dict, data string) string {
	return stream("/PatternType 1 /TilingType 1 "+dict, data)
}

// patternPopplerFixtures join popplerFixtures: tiling patterns of both paint
// types, negative steps, nesting, a stroke, a pattern in a form, and an image
// mask painted with a pattern.
var patternPopplerFixtures = map[string]fixture{
	"tiling_coloured": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 50 re f /Pattern CS /P SCN 8 w 10 70 m 90 90 l S",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >>",
			"1 0 0 rg 0 0 5 5 re f 0 0 1 rg 5 5 5 5 re f")},
	},
	"tiling_uncoloured": {
		page:    "/Resources << /Pattern << /P 5 0 R >> /ColorSpace << /CS0 [/Pattern /DeviceRGB] >> >>",
		content: "/CS0 cs 0 0 1 /P scn 0 0 50 100 re f 1 0 0 /P scn 50 0 50 100 re f",
		objs: []string{tilePattern("/PaintType 2 /BBox [0 0 8 8] /XStep 8 /YStep 8 /Resources << >>",
			"0 1 0 rg 1 1 m 7 1 l 4 7 l h f")},
	},
	"tiling_negative": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 5 5 90 90 re f",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 12 6] /XStep -15 /YStep -9 /Matrix [1 0 0 1 3 2] /Resources << >>",
			"0 0.5 0 rg 0 0 12 6 re f")},
	},

	"tiling_nested": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{
			tilePattern("/PaintType 1 /BBox [0 0 40 40] /XStep 50 /YStep 50 /Resources << /Pattern << /Q 6 0 R >> >>",
				"/Pattern cs /Q scn 0 0 40 40 re f"),
			tilePattern("/PaintType 1 /BBox [0 0 4 4] /XStep 4 /YStep 4 /Resources << >>", "1 0 0 rg 0 0 2 2 re f"),
		},
	},
	"tiling_form": {
		page:    "/Resources << /XObject << /Fm 5 0 R >> >>",
		content: "q 1 0 0 1 10 10 cm /Fm Do Q",
		objs: []string{
			stream("/Type /XObject /Subtype /Form /BBox [0 0 40 40] /Matrix [2 0 0 2 0 0] /Resources << /Pattern << /P 6 0 R >> >>",
				"/Pattern cs /P scn 0 0 40 40 re f"),
			tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >>", "0 0 1 rg 0 0 5 5 re f"),
		},
	},
	"tiling_imagemask": {
		page:    "/Resources << /Pattern << /P 5 0 R >> /XObject << /Mk 6 0 R >> >>",
		content: "/Pattern cs /P scn q 80 0 0 80 10 10 cm /Mk Do Q",
		objs: []string{
			tilePattern("/PaintType 1 /BBox [0 0 6 6] /XStep 6 /YStep 6 /Resources << >>", "1 0 0 rg 0 0 3 6 re f 0 0 1 rg 3 0 3 6 re f"),
			stream("/Type /XObject /Subtype /Image /Width 8 /Height 8 /ImageMask true", "\x0f\x0f\x0f\x0f\xf0\xf0\xf0\xf0"),
		},
	},
}

// latticeFixtures are drawn by litho alone: poppler 26.09.0 tiles a turned
// lattice with periods rounded to whole pixels (11.5 pixels apart draw 12
// apart) and a fractional step without scaling the cell (a 7.5 by 7.5 cell
// leaves a seam every 8 pixels), where these tests pin the exact spacing and
// the scaled cell [renderer.tilingFill] draws.
var latticeFixtures = map[string]fixture{
	"tiling_rotated": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Matrix [0.866 0.5 -0.5 0.866 50 50] /Resources << >>",
			"0 0 1 rg 0 0 5 10 re f")},
	},
	"tiling_fractional": {
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{stream("/PatternType 1 /TilingType 2 /PaintType 1 /BBox [0 0 7.5 7.5] /XStep 7.5 /YStep 7.5 /Resources << >>",
			"0 g 0 0 3 7.5 re f")},
	},
}

func init() {
	maps.Copy(popplerFixtures, patternPopplerFixtures)
}

func TestTilingColoured(t *testing.T) {
	t.Parallel()
	img, report := draw(t, patternPopplerFixtures["tiling_coloured"])
	if len(report.Unsupported) != 0 {
		t.Errorf("report %v, want nothing left out", report.Unsupported)
	}
	// User (2, 2) is device (2, 97); (7, 7) is (7, 92).
	expect(t, img, 8, map[[2]int]rgb{
		{2, 97}: red, {7, 92}: blue, {7, 97}: paper, {12, 97}: red, {47, 52}: blue, {50, 40}: paper,
	})
}

func TestTilingUncoloured(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, patternPopplerFixtures["tiling_uncoloured"])
	// The cell's own green is ignored (ISO 32000-1, 8.7.3.3): each half
	// paints the colour scn gave.
	expect(t, img, 8, map[[2]int]rgb{{4, 96}: blue, {52, 96}: red, {1, 92}: paper})
}

func TestTilingNegativeSteps(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, patternPopplerFixtures["tiling_negative"])
	green := rgb{0, 128, 0}
	// Cells sit at x = 3 + 15i, y = 2 + 9j, each 12 by 6.
	expect(t, img, 8, map[[2]int]rgb{
		{10, 93}: green, {16, 93}: paper, {20, 93}: green, {10, 91}: paper, {10, 87}: green,
	})
}

func TestTilingRotated(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, latticeFixtures["tiling_rotated"])
	// Pattern x = 0.866 (ux - 50) + 0.5 (uy - 50) for user (ux, uy): blue
	// where it lies in [0, 5] modulo 10.
	checked := 0
	for y := 0; y < 100; y += 3 {
		for x := 0; x < 100; x += 3 {
			ux, uy := float64(x)+0.5, 100-float64(y)-0.5
			px := math.Mod(0.866*(ux-50)+0.5*(uy-50), 10)
			if px < 0 {
				px += 10
			}
			switch {
			case px > 1 && px < 4:
				expect(t, img, 8, map[[2]int]rgb{{x, y}: blue})
			case px > 6 && px < 9:
				expect(t, img, 8, map[[2]int]rgb{{x, y}: paper})
			default:
				continue
			}
			checked++
		}
	}
	if checked < 500 {
		t.Fatalf("checked %d pixels", checked)
	}
}

func TestTilingFractionalStep(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, latticeFixtures["tiling_fractional"])
	// A step of 7.5 pixels rounds to 8, the bar of 3 scaled to 3.2 (Table
	// 75, /TilingType 1 spacing for every type).
	want := map[[2]int]rgb{}
	for i := range 12 {
		want[[2]int{8*i + 1, 50}] = black
		want[[2]int{8*i + 2, 3}] = black
		want[[2]int{8*i + 5, 50}] = paper
	}
	expect(t, img, 8, want)
}

// TestTilingCellUnadjusted pins that a tiling cell paints without stroke
// adjustment, from the initial /SA false, where the page's own hairline
// snaps to one row: sharednested_2b strokes a 5 by 5 square in a 10 by 10
// cell at the default width of one pixel, which poppler 26.09.0 and PDFium
// draw at half strength across two rows, its bottom edge on the cell's /BBox
// clipped to the half inside.
func TestTilingCellUnadjusted(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, fixture{
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "q /Pattern cs /P scn 0 0 100 100 re f Q 0 G 20 50 m 80 50 l S",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >>",
			"0 G 0 0 5 5 re S 0 g 7.25 7.25 0.5 0.5 re f")},
	})
	grey, faint := rgb{128, 128, 128}, rgb{191, 191, 191}
	// The cell at the origin spans device rows 90 to 99. Its square's top
	// edge (user y 5, device 95) covers half of rows 94 and 95, its bottom
	// edge (device 100) and left edge (device x 0) the half of row 99 and
	// column 0 inside the /BBox, and the quarter-pixel square a quarter of
	// pixel (7, 92).
	expect(t, img, 8, map[[2]int]rgb{
		{2, 94}: grey, {2, 95}: grey, {2, 99}: grey, {0, 97}: grey, {2, 97}: paper, {7, 92}: faint,
	})
	// The page's hairline at device y 50 snaps to one solid row.
	if a, b := at(t, img, 50, 49), at(t, img, 50, 50); !close8(a, black, 8) && !close8(b, black, 8) {
		t.Errorf("page hairline rows 49, 50 = %v, %v, want one black", a, b)
	}
}

func TestTilingNested(t *testing.T) {
	t.Parallel()
	img, report := draw(t, patternPopplerFixtures["tiling_nested"])
	if report.Unsupported[Skipped] != 0 {
		t.Errorf("report %v, want no skip", report.Unsupported)
	}
	expect(t, img, 8, map[[2]int]rgb{{1, 98}: red, {3, 98}: paper, {45, 98}: paper, {51, 98}: red})
}

func TestTilingInForm(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, patternPopplerFixtures["tiling_form"])
	// The pattern maps into the form's space (ISO 32000-1, 8.7.2), scaled
	// by its /Matrix: cells of 20 device pixels from (10, 10).
	expect(t, img, 8, map[[2]int]rgb{{15, 85}: blue, {25, 85}: paper, {35, 85}: blue, {15, 75}: paper})
}

func TestTilingImageMask(t *testing.T) {
	t.Parallel()
	img, report := draw(t, patternPopplerFixtures["tiling_imagemask"])
	if len(report.Unsupported) != 0 {
		t.Errorf("report %v, want nothing left out", report.Unsupported)
	}
	// The mask's top half paints its left columns (sample 0 paints), the
	// pattern showing through: stripes of 3 units from x = 0.
	expect(t, img, 8, map[[2]int]rgb{{14, 15}: red, {16, 15}: blue, {70, 15}: paper, {80, 80}: red})
}

func TestTilingSelfReference(t *testing.T) {
	t.Parallel()
	_, report := draw(t, fixture{
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << /Pattern << /P 5 0 R >> >>",
			"/Pattern cs /P scn 0 0 10 10 re f")},
	})
	if report.Unsupported[Skipped] == 0 {
		t.Errorf("report %v, want the self-reference skipped", report.Unsupported)
	}
}

// manyCells is a fixture that fills the page with a pattern whose /BBox is side
// steps of 10 wide and high. Its content is one square per step, half
// transparent, under a rotation m gives.
func manyCells(side float64, m string) fixture {
	return fixture{
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{tilePattern(
			fmt.Sprintf("/PaintType 1 /BBox [0 0 %[1]v %[1]v] /XStep 10 /YStep 10 /Matrix [%[2]s] /Resources << /ExtGState << /G << /ca 0.5 >> >> >>", 10*side, m),
			"/G gs 1 0 0 rg 0 0 5 5 re f 0 1 0 rg 12 2 5 5 re f 0 0 1 rg 3 23 5 5 re f")},
	}
}

func TestTilingManyCells(t *testing.T) {
	t.Parallel()
	// A /BBox of 100 steps a side overlaps 102 by 102 cells of a tile, which
	// run one by one, and one of 200 passes maxCellRuns: the cells inks the
	// same, so both draw alike.
	for name, m := range map[string]string{
		"upright":  "1 0 0 1 3 4",
		"turned":   "0 1 -1 0 3 4",
		"mirrored": "-1 0 0 1 3 4",
		"rotated":  "0.8 0.6 -0.6 0.8 3 4",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want, few := draw(t, manyCells(100, m))
			got, many := draw(t, manyCells(200, m))
			if few.Unsupported[Skipped] != 0 || many.Unsupported[Skipped] != 0 {
				t.Fatalf("reports %v and %v, want nothing skipped", few.Unsupported, many.Unsupported)
			}
			if at(t, want, 50, 50) == paper && at(t, want, 53, 53) == paper {
				t.Fatal("the pattern painted nothing")
			}
			for i, v := range want.Pix {
				if d := int(v) - int(got.Pix[i]); d < -2 || d > 2 {
					t.Fatalf("byte %d is %d with cells run once each and %d with one repeated", i, v, got.Pix[i])
				}
			}
		})
	}
}

func TestTilingDenseCells(t *testing.T) {
	t.Parallel()
	const page = "/Resources << /Pattern << /P 5 0 R >> >>"
	const content = "/Pattern cs /P scn 0 0 100 100 re f"
	for name, tc := range map[string]struct {
		pattern string
		want    rgb
	}{
		// A step of a tenth of a pixel under a /BBox a thousand steps wide.
		"opaque": {tilePattern("/PaintType 1 /BBox [0 0 100 100] /XStep 0.1 /YStep 0.1 /Resources << >>", "0 g 0 0 1 1 re f"), rgb{0, 0, 0}},
		// Each point lies under 100 squares of alpha 0.01, 0.366 of the paper
		// left through.
		"faint": {tilePattern("/PaintType 1 /BBox [0 0 100 100] /XStep 0.1 /YStep 0.1 /Resources << /ExtGState << /G << /ca 0.01 >> >> >>", "/G gs 0 g 0 0 1 1 re f"), rgb{93, 93, 93}},
		// The /BBox some producers give a cell with no bounds of its own.
		"wide box": {tilePattern("/PaintType 1 /BBox [-32767 -32767 32767 32767] /XStep 10 /YStep 10 /Resources << >>", "0 g 0 0 10 10 re f"), rgb{0, 0, 0}},
		"empty":    {tilePattern("/PaintType 1 /BBox [-32767 -32767 32767 32767] /XStep 10 /YStep 10 /Resources << >>", "0 g"), paper},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			img, report := draw(t, fixture{page: page, content: content, objs: []string{tc.pattern}})
			if report.Unsupported[Skipped] != 0 {
				t.Errorf("report %v, want nothing skipped", report.Unsupported)
			}
			expect(t, img, 3, map[[2]int]rgb{{20, 20}: tc.want, {50, 50}: tc.want, {77, 31}: tc.want})
		})
	}
}

// TestTilingInkFarSmallerThanTheBox checks that content far smaller than a pixel
// of the grid [renderer.inkBox] looks for it on, 256 units here, is found: each
// cell draws as the same one whose /BBox is close around its content.
func TestTilingInkFarSmallerThanTheBox(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		step               float64
		resources, content string
	}{
		"square":         {0.02, "", "0 g 0.003 0.003 0.01 0.01 re f"},
		"distant square": {0.02, "", "0 g 20000.003 -31000.007 0.01 0.01 re f"},
		"hairline":       {0.5, "", "0 G 0 w 0.1 0.1 m 0.3 0.2 l S"},
		"level hairline": {0.5, "", "0 G 0 w 0.1 0.1 m 0.3 0.1 l S"},
		"thin fill":      {0.02, "", "0 g 0.1 0.1 0.3 0.002 re f"},
		"glyph":          {0.5, "/Font << /F 5 0 R >>", "0 g BT /F 1 Tf 0.1 0.1 Td (A) Tj ET"},
		"image":          {0.02, "/XObject << /I 9 0 R >>", "q 0.01 0 0 0.01 0.003 0.003 cm /I Do Q"},
		"group":          {0.02, "/XObject << /G 10 0 R >>", "/G Do"},
		"shading":        {0.02, "/Shading << /S << /ShadingType 2 /ColorSpace /DeviceGray /Coords [0 0 1 0] /Extend [true true] /Function << /FunctionType 2 /Domain [0 1] /C0 [0] /C1 [0] /N 1 >> >> >>", "q 0.003 0.003 0.01 0.01 re W n /S sh Q"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// An image paints the pixels whose centre it covers, so its page is half a
			// unit wide and drawn at 200 pixels to the unit.
			media, dpi := "", 72.0
			if name == "image" {
				media, dpi = "/MediaBox [0 0 0.5 0.5] ", 72*200
			}
			render := func(box string) *image.NRGBA {
				doc, pg := open(t, fixture{page: media + "/Resources << /Pattern << /P 8 0 R >> >>", content: "/Pattern cs /P scn 0 0 100 100 re f", objs: append(trueTypeObjs(),
					tilePattern(fmt.Sprintf("/PaintType 1 /BBox [%s] /XStep %v /YStep %v /Resources << %s >>", box, tc.step, tc.step, tc.resources), tc.content),
					stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x00"),
					stream("/Type /XObject /Subtype /Form /BBox [-32767 -32767 32767 32767] /Group << /S /Transparency >>", "0 g 0.003 0.003 0.01 0.01 re f"),
				)}.bytes(), models.Limits{})
				c, report, err := Render(t.Context(), doc, pg, Options{DPI: dpi, Background: white})
				if err != nil {
					t.Fatal(err)
				}
				if len(report.Unsupported) != 0 {
					t.Errorf("report %v, want nothing left out", report.Unsupported)
				}
				return c.Image()
			}
			tight := "-100 -100 100 100"
			if name == "distant square" {
				tight = "19900 -31100 20100 -30900"
			}
			got, want := render("-32767 -32767 32767 32767"), render(tight)
			if bytes.Count(want.Pix, []byte{255}) == len(want.Pix) {
				t.Fatal("the pattern painted nothing")
			}
			for i, v := range want.Pix {
				if d := int(v) - int(got.Pix[i]); d < -1 || d > 1 {
					t.Fatalf("byte %d is %d, and %d under a close /BBox", i, got.Pix[i], v)
				}
			}
		})
	}
}

func TestTilingCellPastRenderPixels(t *testing.T) {
	t.Parallel()
	// Cells that overlap in a raster past the budget end the render, naming the
	// limit: a page that lacks them would look whole.
	data := fixture{
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs:    []string{tilePattern("/PaintType 1 /BBox [0 0 400 400] /XStep 2 /YStep 2 /Resources << >>", "0 g 0 0 400 400 re f")},
	}.bytes()
	doc, pg := open(t, data, models.Limits{MaxRenderPixels: 100_000})
	_, _, err := Render(t.Context(), doc, pg, Options{DPI: 72, Background: white})
	if !errors.Is(err, ErrTooLarge) || limits.Field(err) != "MaxRenderPixels" {
		t.Errorf("Render() = %v, want ErrTooLarge naming MaxRenderPixels", err)
	}
	doc, pg = open(t, data, models.Limits{MaxRenderPixels: 400_000})
	if _, _, err := Render(t.Context(), doc, pg, Options{DPI: 72, Background: white}); err != nil {
		t.Errorf("Render() with a larger limit = %v", err)
	}
}

func TestTilingBadPatterns(t *testing.T) {
	t.Parallel()
	for name, dict := range map[string]string{
		"zero step":   "/PaintType 1 /BBox [0 0 10 10] /XStep 0 /YStep 10",
		"paint type":  "/PaintType 3 /BBox [0 0 10 10] /XStep 10 /YStep 10",
		"no bbox":     "/PaintType 1 /XStep 10 /YStep 10",
		"uncoloured":  "/PaintType 2 /BBox [0 0 10 10] /XStep 10 /YStep 10",
		"nan matrix":  "/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Matrix [0 0 0 0 0 0]",
		"short array": "/PaintType 1 /BBox [0 0 10] /XStep 10 /YStep 10",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			img, _ := draw(t, fixture{
				page:    "/Resources << /Pattern << /P 5 0 R >> >>",
				content: "/Pattern cs /P scn 0 0 100 100 re f",
				objs:    []string{tilePattern(dict, "0 g 0 0 10 10 re f")},
			})
			expect(t, img, 0, map[[2]int]rgb{{50, 50}: paper})
		})
	}
}

func BenchmarkTilingFill(b *testing.B) {
	data := patternPopplerFixtures["tiling_coloured"].bytes()
	doc, pg := open(b, data, models.Limits{})
	for b.Loop() {
		if _, _, err := Render(context.Background(), doc, pg, Options{DPI: 300}); err != nil {
			b.Fatal(err)
		}
	}
}

// TestTilingFractionalOriginHasNoSeams pins that cells which fill their
// /BBox meet without a seam when the pattern's origin falls between device
// pixels: the tile is laid on whole pixels, as its period is, so no two
// cells share an edge pixel each covers in part. poppler 26.09.0 draws
// such a pattern seamless; a seam lets the paper show through every cell
// edge.
func TestTilingFractionalOriginHasNoSeams(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, fixture{
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{tilePattern("/PaintType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Matrix [1 0 0 1 0.4 0.3] /Resources << >>",
			"0 0 1 rg 0 0 10 10 re f")},
	})
	want := map[[2]int]rgb{}
	for i := 1; i < 9; i++ {
		want[[2]int{10 * i, 50}] = blue
		want[[2]int{50, 10 * i}] = blue
		want[[2]int{10*i + 1, 10*i - 1}] = blue
	}
	expect(t, img, 8, want)
}

// TestTilingNoDistortionHasNoSeams pins that a /TilingType 2 pattern whose
// cell fills its step, at a period that is no whole number of pixels, covers
// the painted area: PowerPoint's PDF export fills a textured background with
// such a pattern, an image scaled to the cell, and cells drawn at their true
// size a pixel apart let the paper show as a grid over the slide.
func TestTilingNoDistortionHasNoSeams(t *testing.T) {
	t.Parallel()
	img, _ := draw(t, fixture{
		page:    "/Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn 0 0 100 100 re f",
		objs: []string{stream("/PatternType 1 /TilingType 2 /PaintType 1 /BBox [0 0 17 17] /XStep 17 /YStep 17 /Matrix [1.3776 0 0 1.3776 0.3 0.7] /Resources << >>",
			"0 0 1 rg 0 0 17 17 re f")},
	})
	want := map[[2]int]rgb{}
	for i := 2; i < 98; i++ {
		want[[2]int{i, 50}] = blue
		want[[2]int{50, i}] = blue
		want[[2]int{i, i}] = blue
	}
	expect(t, img, 8, want)
}

// TestTilingCellStartsAtDefaultTransparency fills a purple square with a
// green pattern under /BM /Multiply and /ca 0.5. ISO 32000-1, 11.6.7
// encloses the pattern definition in an implicit transparency group whose
// "parameters related to transparency (blend mode, soft mask, and alpha
// constant) shall be initialized to their standard default values", and
// the state in force at the fill composites the cell's result. A cell that
// sets /BM /Normal and full alpha at its head therefore draws what one
// that sets nothing draws, with one cell over the fill and with many: the
// green multiplied over the purple, at half opacity.
func TestTilingCellStartsAtDefaultTransparency(t *testing.T) {
	t.Parallel()
	fill := func(cell float64, reset bool) fixture {
		data := fmt.Sprintf("0 1 0 rg 0 0 %g %g re f", cell, cell)
		res := "<< >>"
		if reset {
			data = "/GN gs " + data
			res = "<< /ExtGState << /GN << /Type /ExtGState /BM /Normal /ca 1 /CA 1 >> >> >>"
		}
		return fixture{
			page:    "/Resources << /Pattern << /P 5 0 R >> /ExtGState << /GM << /Type /ExtGState /BM /Multiply /ca 0.5 >> >> >>",
			content: "0.5 0.2 0.9 rg 0 0 100 100 re f /GM gs /Pattern cs /P scn 0 0 100 100 re f",
			objs:    []string{tilePattern(fmt.Sprintf("/PaintType 1 /BBox [0 0 %g %g] /XStep %g /YStep %g /Resources %s", cell, cell, cell, cell, res), data)},
		}
	}
	// Purple (128, 51, 230) times green, half over purple: (64, 51, 115).
	want := rgb{64, 51, 115}
	for _, cell := range []float64{200, 10} {
		plain, _ := draw(t, fill(cell, false))
		reset, _ := draw(t, fill(cell, true))
		expect(t, plain, 2, map[[2]int]rgb{{50, 50}: want})
		if !bytes.Equal(plain.Pix, reset.Pix) {
			t.Errorf("cell of %g: the written reset changes the drawing", cell)
		}
	}
}
