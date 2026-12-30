package page

import (
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestTilingOfHugeSteps paints with a pattern whose steps pass what an int64
// holds: one cell shows, as with steps past the page.
func TestTilingOfHugeSteps(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"200", "4000000000", "9999999999999999999999", "-9999999999999999999999"} {
		f := fixture{
			page:    "/Resources << /Pattern << /P 5 0 R >> >>",
			content: "/Pattern cs /P scn 0 0 100 100 re f",
			objs: []string{stream("/Type /Pattern /PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 50 50] /XStep "+step+" /YStep "+step+" /Resources << >>",
				"1 0 0 rg 0 0 50 50 re f")},
		}
		doc, pg := open(t, f.bytes(), models.Limits{})
		c, report, err := Render(t.Context(), doc, pg, f.options())
		if err != nil || report.Unsupported[Skipped] != 0 {
			t.Errorf("steps of %s: %v, %v", step, err, report.Unsupported)
			continue
		}
		expect(t, c.Image(), 0, map[[2]int]rgb{{20, 80}: red, {80, 80}: {255, 255, 255}, {20, 20}: {255, 255, 255}})
	}
}
