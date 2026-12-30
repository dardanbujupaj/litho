package page

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/models"
)

// meshObject returns a mesh (ISO 32000-1, 8.7.4.5.5) of one black triangle over
// the lower left half of the square at (x, y), 50 units a side, and of n
// vertices that paint nothing.
func meshObject(x, y byte, n int) string {
	return deflated("/ShadingType 4 /ColorSpace /DeviceGray /BitsPerCoordinate 8 /BitsPerComponent 8 /BitsPerFlag 8 /Decode [0 255 0 255 0 1]",
		append([]byte{0, x, y, 0, 0, x + 50, y, 0, 0, x, y + 50, 0}, make([]byte, 4*n)...))
}

// deflated is [stream] with its data compressed.
func deflated(dict string, data []byte) string {
	var out bytes.Buffer
	w := zlib.NewWriter(&out)
	_, _ = w.Write(data) // a write into a buffer
	_ = w.Close()
	return stream(dict+" /Filter /FlateDecode", out.String())
}

// meshes is a page of n meshes, objects 5 onwards, that the shading resources
// S0 onwards name, and the patterns P0 onwards.
func meshes(content string, n, vertices int) fixture {
	var shadings, patterns strings.Builder
	f := fixture{content: content}
	for i := range n {
		fmt.Fprintf(&shadings, "/S%d %d 0 R ", i, 5+i)
		fmt.Fprintf(&patterns, "/P%d << /PatternType 2 /Shading %d 0 R >> ", i, 5+i)
		f.objs = append(f.objs, meshObject(byte(50*(i%2)), byte(50*(i/2%2)), vertices))
	}
	f.page = fmt.Sprintf("/Resources << /Shading << %s >> /Pattern << %s >> /Font << /F << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >>", &shadings, &patterns)
	return f
}

// TestCompiledShadingsHeld draws ten meshes of 200,000 vertices, then a glyph:
// what the render holds there is the page and the last mesh, not the ten. Not
// parallel: it reads the process's heap.
func TestCompiledShadingsHeld(t *testing.T) {
	const n = 10
	var paint strings.Builder
	for i := range n {
		fmt.Fprintf(&paint, "/S%d sh /Pattern cs /P%d scn 0 0 100 100 re f ", i, i)
	}
	f := meshes(paint.String()+"BT /F 10 Tf (a) Tj ET", n, 200_000)
	doc, pg := open(t, f.bytes(), models.Limits{MaxStreamBytes: 1 << 20})
	heap := func() int64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc) //nolint:gosec // a heap fits in 63 bits
	}
	var held int64
	opts := f.options()
	opts.Glyph = func(geom.Point, geom.Rect) { held = heap() }
	before := heap()
	c, report, err := Render(t.Context(), doc, pg, opts)
	if err != nil || report.Unsupported[Skipped] != 0 {
		t.Fatalf("Render() = %v, %v", err, report.Unsupported)
	}
	expect(t, c.Image(), 0, map[[2]int]rgb{{10, 90}: {0, 0, 0}, {60, 90}: {0, 0, 0}, {10, 40}: {0, 0, 0}, {60, 40}: {0, 0, 0}, {45, 55}: {255, 255, 255}})
	// A mesh holds 6 MB, once for its shading and its pattern.
	if held == 0 || held-before > 16<<20 {
		t.Errorf("the render holds %d MB after %d meshes", (held-before)>>20, n)
	}
}

// TestShadingsCompiledAgain draws two meshes in turn, neither of which leaves
// room for the other: each paints as it does when both are kept, and compiling
// them again counts in the work of the render.
func TestShadingsCompiledAgain(t *testing.T) {
	t.Parallel()
	const turns, vertices = 20, 10_000
	f := meshes(strings.Repeat("/S0 sh /S1 sh ", turns), 2, vertices)
	black := map[[2]int]rgb{{10, 90}: {0, 0, 0}, {60, 90}: {0, 0, 0}, {45, 55}: {255, 255, 255}, {95, 55}: {255, 255, 255}}
	// Three values a vertex, read once and drawn each time.
	drawn := int64(2*turns*vertices*3*costFill) / costOperator
	for _, tc := range []struct {
		name        string
		bytes, work int64
		fails       bool
	}{
		{"both kept", 64 << 20, drawn + drawn/2, false},
		{"one kept", 64 << 10, 2*drawn + drawn/2, false},
		{"one kept, past the work", 64 << 10, drawn + drawn/2, true},
	} {
		doc, pg := open(t, f.bytes(), models.Limits{MaxStreamBytes: tc.bytes})
		opts := f.options()
		opts.operators = tc.work
		c, _, err := Render(t.Context(), doc, pg, opts)
		if tc.fails {
			if !errors.Is(err, ErrTooMuchWork) || limits.Field(err) != "MaxRenderPixels" {
				t.Errorf("%s: %v, want ErrTooMuchWork", tc.name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		expect(t, c.Image(), 0, black)
	}
}

// TestDamagedShadingCountsEachUse checks that a shading that does not compile is
// counted at each use, kept or not.
func TestDamagedShadingCountsEachUse(t *testing.T) {
	t.Parallel()
	f := meshes("/S0 sh /S0 sh /Pattern cs /P0 scn 0 0 9 9 re f", 0, 0)
	f.page = "/Resources << /Shading << /S0 5 0 R >> /Pattern << /P0 << /PatternType 2 /Shading 5 0 R >> >> >>"
	f.objs = []string{"<< /ShadingType 2 /ColorSpace /DeviceGray >>"}
	if _, report := draw(t, f); report.Unsupported[Skipped] != 3 {
		t.Errorf("skipped %v, want 3", report.Unsupported)
	}
}

// TestShadingPastStreamBytes draws a shading whose vertex data or function
// samples pass MaxStreamBytes: the render ends, naming the limit, in place of a
// page without it, and draws once the limit is raised.
func TestShadingPastStreamBytes(t *testing.T) {
	t.Parallel()
	const samples = 50_000
	page := "/Resources << /Shading << /S0 5 0 R >> /Pattern << /P0 << /PatternType 2 /Shading 5 0 R >> >> >>"
	axial := []string{
		"<< /ShadingType 2 /ColorSpace /DeviceGray /Coords [0 0 100 0] /Function 6 0 R >>",
		deflated(fmt.Sprintf("/FunctionType 0 /Domain [0 1] /Range [0 1] /Size [%d] /BitsPerSample 8", samples), make([]byte, samples)),
	}
	for name, f := range map[string]fixture{
		"shading":  {page: page, content: "/S0 sh", objs: []string{meshObject(0, 0, samples/4)}},
		"pattern":  {page: page, content: "/Pattern cs /P0 scn 0 0 100 100 re f", objs: []string{meshObject(0, 0, samples/4)}},
		"function": {page: page, content: "/S0 sh", objs: axial},
	} {
		for limit, fails := range map[int64]bool{samples - 1: true, 2 * samples: false} {
			doc, pg := open(t, f.bytes(), models.Limits{MaxStreamBytes: limit})
			c, _, err := Render(t.Context(), doc, pg, f.options())
			if fails {
				if !errors.Is(err, ErrTooLarge) || limits.Field(err) != "MaxStreamBytes" {
					t.Errorf("%s within %d bytes: %v, want ErrTooLarge naming MaxStreamBytes", name, limit, err)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s within %d bytes: %v", name, limit, err)
				continue
			}
			expect(t, c.Image(), 0, map[[2]int]rgb{{10, 90}: {0, 0, 0}})
		}
	}
}
