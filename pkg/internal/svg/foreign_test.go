package svg

import (
	"context"
	"math"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// foreignStub lays a foreign object out as a red square twice the box's
// width and height, from its top left, with its links.
type foreignStub struct {
	links []typeset.Link
}

func (f *foreignStub) layOut(_ context.Context, _ *html.Node, w, h float64) ([]typeset.Fragment, []typeset.Link) {
	return []typeset.Fragment{&typeset.Path{Ops: typeset.RectOps(typeset.Rect{X: 0, Y: 0, Width: 2 * w, Height: 2 * h}), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}}, f.links
}

// parseForeign parses src with the stub laying out its foreign objects.
func parseForeign(t *testing.T, src string, f *foreignStub) *Document {
	t.Helper()
	d, err := Parse(context.Background(), []byte(src), Options{Fonts: ahem(t), Foreign: f.layOut})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestDraw_ForeignObject holds where a foreign object's content goes (SVG
// 2, 5.9): in its box at x and y, under its transform, clipped to the box
// unless its overflow is visible, and nowhere for a box of no size.
func TestDraw_ForeignObject(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		src    string
		probes []probe
	}{
		{"clipped", `<svg width="100" height="100"><foreignObject x="20" y="30" width="40" height="20"/></svg>`,
			[]probe{{25, 35, red}, {55, 45, red}, {65, 45, white}, {25, 55, white}, {15, 35, white}}},
		{"visible", `<svg width="100" height="100"><foreignObject x="20" y="30" width="40" height="20" overflow="visible"/></svg>`,
			[]probe{{25, 35, red}, {65, 45, red}, {95, 65, red}}},
		{"transform", `<svg width="100" height="100"><g transform="translate(50 0) scale(2)"><foreignObject width="10" height="10"/></g></svg>`,
			[]probe{{55, 5, red}, {68, 18, red}, {72, 5, white}, {45, 5, white}}},
		{"no-size", `<svg width="100" height="100"><foreignObject width="40"/></svg>`,
			[]probe{{5, 5, white}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := parseForeign(t, tt.src, &foreignStub{})
			checkProbes(t, drawDoc(t, d, 100, 100), 40, tt.probes)
		})
	}
}

// TestDraw_ForeignObjectUnderDeepGroups draws the content of an object under
// more opacities than the drawing nests groups, at their product.
func TestDraw_ForeignObjectUnderDeepGroups(t *testing.T) {
	t.Parallel()
	const deep = maxGroupNesting + 1
	d := parseForeign(t, `<svg width="10" height="10">`+strings.Repeat(`<g opacity="0.5">`, deep)+`<foreignObject width="5" height="5"/>`+strings.Repeat(`</g>`, deep)+`</svg>`, &foreignStub{})
	alpha, found := 1.0, false
	var walk func(frags []typeset.Fragment, a float64)
	walk = func(frags []typeset.Fragment, a float64) {
		for _, f := range frags {
			switch f := f.(type) {
			case *typeset.Group:
				walk(f.Content, a*f.Opacity)
			case *typeset.Path:
				alpha, found = a, true
			}
		}
	}
	walk(d.Draw(t.Context(), typeset.Rect{Width: 10, Height: 10}), 1)
	if !found || math.Abs(alpha-math.Pow(0.5, deep)) > 1e-9 {
		t.Errorf("content drawn %v at opacity %v, want %v", found, alpha, math.Pow(0.5, deep))
	}
}

// TestDraw_ForeignObjectWithoutLayout holds that a drawing with nothing
// to lay foreign objects out with warns of them, and that a switch then
// draws the fallback after one, as draw.io's exports hold.
func TestDraw_ForeignObjectWithoutLayout(t *testing.T) {
	t.Parallel()
	d := parse(t, `<svg width="100" height="100"><switch><foreignObject width="100" height="100" requiredFeatures="http://www.w3.org/TR/SVG11/feature#Extensibility"/><rect width="100" height="100" fill="lime"/></switch><foreignObject width="1" height="1"/></svg>`)
	checkProbes(t, drawDoc(t, d, 100, 100), 40, []probe{{50, 50, lime}})
	found := false
	for _, w := range d.Warnings() {
		found = found || w.Message == "foreign objects are not drawn"
	}
	if !found {
		t.Errorf("warnings %+v", d.Warnings())
	}
}

// TestDraw_ForeignObjectCountsItsContent charges what a foreign object's
// content paints for each instance: markers repeating an object whose layout
// paints many fragments are all drawn, or refused by the memory budget.
func TestDraw_ForeignObjectCountsItsContent(t *testing.T) {
	t.Parallel()
	many := func(_ context.Context, _ *html.Node, w, h float64) ([]typeset.Fragment, []typeset.Link) {
		out := make([]typeset.Fragment, 1000)
		for i := range out {
			out[i] = &typeset.Path{Ops: typeset.RectOps(typeset.Rect{X: 0, Y: 0, Width: w, Height: h}), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}
		}
		return out, nil
	}
	src := `<svg width="100" height="100"><defs><marker id="m" markerWidth="4" markerHeight="4"><foreignObject width="4" height="4"/></marker></defs>` +
		`<path d="M0 0` + strings.Repeat(" l 0.1 0", 1000) + `" stroke="black" marker-mid="url(#m)"/></svg>`
	ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	if _, err := Parse(ctx, []byte(src), Options{Fonts: ahem(t), Foreign: many}); limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("under 64 MiB: %v, want the memory budget's refusal", err)
	}
	d, err := Parse(context.Background(), []byte(src), Options{Fonts: ahem(t), Foreign: many})
	if err != nil {
		t.Fatal(err)
	}
	frags := d.Draw(context.Background(), typeset.Rect{Width: 75, Height: 75})
	if n := paths(frags); n != 999*1000+1 || len(d.Warnings()) != 0 {
		t.Errorf("%d paths drawn, warnings %+v; want every one", n, d.Warnings())
	}
}
