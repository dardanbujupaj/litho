package page

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestShadingPatternCostsItsPixels fills small squares through a shading
// pattern (ISO 32000-1, 8.7.4.2) on a large page: each allocates for its own
// pixels, not a coverage of the page. Not parallel: it reads the process's
// allocation count.
func TestShadingPatternCostsItsPixels(t *testing.T) {
	f := fixture{
		page:    "/MediaBox [0 0 1000 1000] /Resources << /Pattern << /P 5 0 R >> >>",
		content: "/Pattern cs /P scn " + strings.Repeat("500 500 8 8 re f ", 50),
		objs: []string{"<< /PatternType 2 /Shading << /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 1000 0] " +
			"/Function << /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [1 0 0] /N 1 >> >> >>"},
	}
	doc, pg := open(t, f.bytes(), models.Limits{})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	c, _, err := Render(context.Background(), doc, pg, f.options())
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, c.Image(), 0, map[[2]int]rgb{{503, 495}: red, {510, 495}: paper})
	// The page's own rasters take 16 and 4 MB; a coverage of the page for
	// each square, 200 MB more.
	if n := after.TotalAlloc - before.TotalAlloc; n > 64<<20 {
		t.Errorf("50 squares of 8 x 8 pixels allocated %d MB", n>>20)
	}
}

// TestMeshPastRenderPixels draws 600 triangles that each cover the page, 6
// million pixels visited: past MaxRenderPixels and 256 times the page the render
// ends, naming the limit, in place of a page without its shading.
func TestMeshPastRenderPixels(t *testing.T) {
	t.Parallel()
	mesh := func(dict string) string {
		return stream(dict+"/ShadingType 4 /ColorSpace /DeviceGray /BitsPerCoordinate 8 /BitsPerComponent 8 /BitsPerFlag 8 /Decode [0 255 0 255 0 1]",
			strings.Repeat("\x00\x00\x00\x00\x00\xff\x00\x00\x00\x00\xff\x00", 600))
	}
	for name, content := range map[string]string{"shading": "/S sh", "pattern": "/Pattern cs /P scn 0 0 100 100 re f"} {
		f := fixture{
			page:    "/Resources << /Shading << /S 5 0 R >> /Pattern << /P 6 0 R >> >>",
			content: content,
			objs:    []string{mesh(""), "<< /PatternType 2 /Shading 5 0 R >>"},
		}
		for _, tc := range []struct {
			pixels int64
			fails  bool
		}{{5_999_999, true}, {6_000_000, false}} {
			t.Run(fmt.Sprintf("%s within %d", name, tc.pixels), func(t *testing.T) {
				t.Parallel()
				doc, pg := open(t, f.bytes(), models.Limits{MaxRenderPixels: tc.pixels})
				c, _, err := Render(t.Context(), doc, pg, f.options())
				if tc.fails {
					if !errors.Is(err, ErrTooLarge) || limits.Field(err) != "MaxRenderPixels" {
						t.Errorf("Render() = %v, want ErrTooLarge naming MaxRenderPixels", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				expect(t, c.Image(), 0, map[[2]int]rgb{{10, 90}: {0, 0, 0}})
			})
		}
	}
}
