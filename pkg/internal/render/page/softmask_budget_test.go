package page

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"maps"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// overBudget is the render pixel budget of the tests below: a 100 x 100
// page fits it, a group over the whole page does not.
var overBudget = models.Limits{MaxRenderPixels: 12_000}

// TestSoftMaskPastBudget checks that a soft mask of the graphics state whose
// group would pass the render pixel budget still masks (ISO 32000-1,
// 11.6.5.2): in bands of rows, each drawn at device resolution, up to
// [maxMaskBands] of them, and coarser past that.
func TestSoftMaskPastBudget(t *testing.T) {
	t.Parallel()
	// The mask's group, four planes and a layer, takes 50,000 pixels. The least
	// budget the page fits leaves 7,500 beside the mask's values, half of which
	// hold 7 rows of the group: 15 bands.
	const whole = 100 * 100 * 5
	for _, kind := range []string{"Luminosity", "Alpha"} {
		f := fixture{
			page:    "/Resources << /ExtGState << /M << /SMask << /S /" + kind + " /G 5 0 R >> >> >> >>",
			content: "0 0 1 rg 0 0 100 100 re f /M gs 1 0 0 rg 0 0 100 100 re f",
			// The skipped image tells whether each band reports what the group
			// leaves out.
			objs: []string{stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency /CS /DeviceGray >> /Resources << /XObject << /I 6 0 R >> >>",
				"1 g 0 0 50 100 re f 1 g 50 0 m 70 0 l 50 100 l f 30 0 0 100 5 0 cm /I Do"),
				stream("/Type /XObject /Subtype /Image /Width 0 /Height 0 /ColorSpace /DeviceGray /BitsPerComponent 8", "")},
		}
		render := func(t *testing.T, pixels int64) (*image.NRGBA, Report) {
			t.Helper()
			doc, pg := open(t, f.bytes(), models.Limits{MaxRenderPixels: pixels})
			c, report, err := Render(context.Background(), doc, pg, f.options())
			if err != nil {
				t.Fatal(err)
			}
			return c.Image(), report
		}
		for _, tc := range []struct {
			name   string
			pixels int64
		}{{"a few bands", whole - 1}, {"most bands", 100 * 100}} {
			t.Run(kind+" in "+tc.name, func(t *testing.T) {
				t.Parallel()
				want, all := render(t, 1_000_000)
				got, report := render(t, tc.pixels)
				if all.Unsupported[Skipped] != 1 || !maps.Equal(all.Unsupported, report.Unsupported) || report.SkippedImages != 1 || report.CoarseMasks != 0 {
					t.Errorf("report %+v, want %+v", report, all)
				}
				if !bytes.Equal(got.Pix, want.Pix) {
					t.Error("the page drawn in bands is not the one drawn whole")
				}
			})
		}
	}
}

// TestSoftMaskPastBands checks that a soft mask that would take more than
// [maxMaskBands] bands is drawn coarser, and that one whose masks have drawn
// [maxBandedShare] budgets of pixels in bands is too.
func TestSoftMaskPastBands(t *testing.T) {
	t.Parallel()
	// A row of the page's mask group takes 1,000 pixels of the 20,000 left
	// beside a knockout group and the mask's values.
	narrow := fixture{
		page:    "/MediaBox [0 0 200 200] /Resources << /XObject << /G 6 0 R >> >>",
		content: "0 0 1 rg 0 0 200 200 re f /G Do",
		objs: []string{
			stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Group << /S /Transparency /CS /DeviceGray >>", "1 g 0 0 50 200 re f"),
			stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency /I true /K true >> /Resources << /ExtGState << /M << /SMask << /S /Luminosity /G 5 0 R >> >> >> >>",
				"/M gs 1 0 0 rg 0 0 100 100 re f"),
		},
	}
	// Each state installs a mask of its own, of the whole page.
	var many strings.Builder
	states := ""
	const masks = 20
	for i := range masks {
		states += fmt.Sprintf("/M%d << /SMask << /S /Luminosity /G 5 0 R >> >> ", i)
		fmt.Fprintf(&many, "/M%d gs 1 0 0 rg 0 0 100 100 re f ", i)
	}
	repeated := fixture{
		page:    "/Resources << /ExtGState << " + states + ">> >>",
		content: many.String(),
		objs:    []string{stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency /CS /DeviceGray >>", "1 g 0 0 50 100 re f")},
	}
	for name, tc := range map[string]struct {
		f      fixture
		pixels int64
		coarse int
	}{
		"bands": {narrow, 50_000, 1},
		// 16 budgets of 12,000 pixels hold 19 masks of 10,000.
		"share": {repeated, 12_000, masks - 19},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc, pg := open(t, tc.f.bytes(), models.Limits{MaxRenderPixels: tc.pixels})
			c, report, err := Render(t.Context(), doc, pg, tc.f.options())
			if err != nil {
				t.Fatal(err)
			}
			if report.CoarseMasks != tc.coarse || len(report.Unsupported) != 0 {
				t.Errorf("report %+v, want %d coarse masks and nothing left out", report, tc.coarse)
			}
			img := c.Image()
			expect(t, img, 2, map[[2]int]rgb{{5, img.Rect.Dy() - 10}: red})
			if c := at(t, img, 95, img.Rect.Dy()-10); c == red {
				t.Error("the mask hides nothing")
			}
		})
	}
}

// TestSoftMaskPastReduction checks that a soft mask that does not fit the
// render pixel budget even at [maxMaskReduction] ends the render, naming the
// limit, rather than hide what the mask lets through. Six nested knockout groups, which no renderer
// elides (11.4.6), hold the budget until a page-wide mask group has too few
// pixels left even at 1/16 of the resolution.
func TestSoftMaskPastReduction(t *testing.T) {
	t.Parallel()
	sizes := []int{560, 320, 180, 160, 126, 80}
	objs := make([]string, 0, len(sizes)+1)
	for i, size := range sizes {
		body := "/G Do"
		res := fmt.Sprintf("/Resources << /XObject << /G %d 0 R >> >>", 7+i)
		if i == len(sizes)-1 {
			body = "/M gs 1 0 0 rg 0 0 100 100 re f"
			res = "/Resources << /ExtGState << /M << /SMask << /S /Luminosity /G 5 0 R >> >> >> >>"
		}
		objs = append(objs, stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 %d %d] /Group << /S /Transparency /I true /K true >> %s", size, size, res), body))
	}
	mask := stream("/Type /XObject /Subtype /Form /BBox [0 0 1000 1000] /Group << /S /Transparency /CS /DeviceGray >>", "1 g 0 0 1000 1000 re f")
	f := fixture{
		page:    "/MediaBox [0 0 1000 1000] /Resources << /XObject << /G 6 0 R >> >>",
		content: "0 0 1 rg 0 0 1000 1000 re f /G Do",
		objs:    append([]string{mask}, objs...),
	}
	doc, pg := open(t, f.bytes(), models.Limits{MaxRenderPixels: 1_000_000})
	_, report, err := Render(context.Background(), doc, pg, f.options())
	if !errors.Is(err, ErrTooLarge) || limits.Field(err) != "MaxRenderPixels" {
		t.Errorf("Render() = %v, want ErrTooLarge naming MaxRenderPixels", err)
	}
	if report.Unsupported[TransparencyOverBudget] != 1 {
		t.Errorf("report %v, want one soft mask over budget", report.Unsupported)
	}
}

// TestGroupPastBudgetKeepsEffects checks that a transparency group past the
// render pixel budget, painted into the page without its group, still
// composites at the alpha and through the soft mask in force at its Do
// (ISO 32000-1, 11.6.6), where it painted its content opaque and unmasked.
func TestGroupPastBudgetKeepsEffects(t *testing.T) {
	t.Parallel()
	group := stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency >>", "1 0 0 rg 0 0 100 100 re f")
	for _, tc := range []struct {
		name, state string
		want        map[[2]int]rgb
	}{
		{"alpha", "/ca 0.5", map[[2]int]rgb{{50, 50}: {128, 0, 128}}},
		{"soft mask", "/SMask << /S /Alpha /G 6 0 R >>", map[[2]int]rgb{{20, 50}: red, {80, 50}: blue}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := fixture{
				page:    "/Resources << /XObject << /I 5 0 R >> /ExtGState << /A << " + tc.state + " >> >> >>",
				content: "0 0 1 rg 0 0 100 100 re f /A gs /I Do",
				objs: []string{group, stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency >>",
					"0 g 0 0 50 100 re f")},
			}
			doc, pg := open(t, f.bytes(), overBudget)
			c, report, err := Render(context.Background(), doc, pg, f.options())
			if err != nil {
				t.Fatal(err)
			}
			if report.Unsupported[TransparencyOverBudget] == 0 {
				t.Errorf("report %v, want the group over budget", report.Unsupported)
			}
			expect(t, c.Image(), 2, tc.want)
		})
	}
}

// TestPatternCellReturnsMaskPixels checks that the soft masks a tiling
// pattern's cells render return their pixels to the render pixel budget
// once the cells are drawn: the page's soft mask after the pattern fits the
// budget only with them back.
func TestPatternCellReturnsMaskPixels(t *testing.T) {
	t.Parallel()
	gray := "/Type /XObject /Subtype /Form /Group << /S /Transparency /CS /DeviceGray >> "
	f := fixture{
		page: "/Resources << /Pattern << /P 5 0 R >> " +
			"/ExtGState << /M << /SMask << /S /Luminosity /G 7 0 R >> >> >> >>",
		content: "/Pattern cs /P scn " + strings.Repeat("0 0 50 50 re f ", 80) + "/M gs 1 0 0 rg 0 0 100 100 re f",
		objs: []string{
			tilePattern("/PaintType 1 /BBox [0 0 50 50] /XStep 50 /YStep 50 "+
				"/Resources << /ExtGState << /C << /SMask << /S /Luminosity /G 6 0 R >> >> >> >>",
				"/C gs 0 1 0 rg 0 0 50 50 re f"),
			stream(gray+"/BBox [0 0 50 50]", "1 g 0 0 50 50 re f"),
			stream(gray+"/BBox [0 0 100 100]", "1 g 0 0 100 100 re f"),
		},
	}
	// The page's mask group over 100 x 100 pixels holds four planes and a
	// layer, 50,000 pixels: it fits with nothing else held, and not beside the
	// values of the masks 80 fills drew, 625 pixels each.
	doc, pg := open(t, f.bytes(), models.Limits{MaxRenderPixels: 50_500})
	c, report, err := Render(context.Background(), doc, pg, f.options())
	if err != nil {
		t.Fatal(err)
	}
	if report.CoarseMasks != 0 || report.Unsupported[TransparencyOverBudget] != 0 {
		t.Errorf("report %+v, want nothing over budget", report)
	}
	expect(t, c.Image(), 2, map[[2]int]rgb{{25, 75}: red, {75, 25}: red})
}
