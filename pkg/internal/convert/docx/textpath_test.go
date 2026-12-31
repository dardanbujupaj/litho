package docx

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// TestVMLTextPath checks Word's fit of a text path to its shape: an
// untrimmed one at the shape's height, stretched to its width, its
// baseline at 0.776 of the height; a trimmed one with its ink stretched
// to the box; the shadow a copy at its offset.
func TestVMLTextPath(t *testing.T) {
	t.Parallel()
	shape := func(trim string) string {
		return `<w:p><w:r><w:pict><v:shapetype id="_x0000_t136" coordsize="21600,21600" o:spt="136"><v:textpath on="t" fitshape="t"/></v:shapetype>` +
			`<v:shape id="w" type="#_x0000_t136" style="width:200pt;height:50pt" fillcolor="red" stroked="f"><v:shadow on="t" offset="3pt,3pt"/>` +
			`<v:textpath style="font-family:&quot;Test Sans&quot;" ` + trim + ` string="AB"/></v:shape></w:pict></w:r></w:p>`
	}
	paths := func(trim string) []*typeset.Path {
		t.Helper()
		pics := find(build(t, shape(trim), nil).root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
		if len(pics) != 1 || pics[0].Alt != "AB" {
			t.Fatalf("%d replaced boxes, want the text path", len(pics))
		}
		var out []*typeset.Path
		for _, f := range pics[0].Picture.Vector(t.Context(), typeset.Rect{Width: 200, Height: 50}) {
			if p, ok := f.(*typeset.Path); ok {
				out = append(out, p)
			}
		}
		if len(out) != 2 {
			t.Fatalf("%d paths, want the shadow and the text", len(out))
		}
		return out
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.01 }
	plain := paths("")
	x0, _, x1, y1, _ := opsBounds(plain[1].Ops)
	if x0 < 0 || x1 > 200 || x1-x0 < 150 || !near(y1, 0.776*50) {
		t.Errorf("untrimmed ink x %.2f..%.2f, bottom %.2f, want within the width, on the baseline %.2f", x0, x1, y1, 0.776*50)
	}
	if sx0, _, _, sy1, _ := opsBounds(plain[0].Ops); !near(sx0, x0+3) || !near(sy1, y1+3) || plain[0].Fill.Color.R != 0.5 {
		t.Errorf("shadow at %.2f, %.2f, colour %v", sx0, sy1, plain[0].Fill.Color)
	}
	if plain[1].Fill.Color != (typeset.Color{R: 1, A: 1}) {
		t.Errorf("text fill %v, want red", plain[1].Fill.Color)
	}
	x0, y0, x1, y1, _ := opsBounds(paths(`trim="t"`)[1].Ops)
	if !near(x0, 0) || !near(y0, 0) || !near(x1, 200) || !near(y1, 50) {
		t.Errorf("trimmed ink %.2f,%.2f..%.2f,%.2f, want the box", x0, y0, x1, y1)
	}
}

// TestVMLTextPath_DrawsEveryLine draws the lines of a text path that follows
// no curve, one under the other in its shape, an empty first one included.
func TestVMLTextPath_DrawsEveryLine(t *testing.T) {
	t.Parallel()
	draw := func(attrs, str string) []typeset.PathOp {
		t.Helper()
		pics := find(build(t, `<w:p><w:r><w:pict><v:shapetype id="_x0000_t136" coordsize="21600,21600" o:spt="136"><v:textpath on="t" fitshape="t"/></v:shapetype>`+
			`<v:shape id="w" type="#_x0000_t136" style="width:200pt;height:50pt" fillcolor="red" stroked="f">`+
			`<v:textpath style="font-family:&quot;Test Sans&quot;" `+attrs+` string="`+str+`"/></v:shape></w:pict></w:r></w:p>`, nil).root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
		if len(pics) != 1 {
			t.Fatalf("%d replaced boxes, want the text path", len(pics))
		}
		for _, f := range pics[0].Picture.Vector(t.Context(), typeset.Rect{Width: 200, Height: 50}) {
			if p, ok := f.(*typeset.Path); ok {
				return p.Ops
			}
		}
		return nil
	}
	one := draw("", "AB")
	for _, str := range []string{"AB&#10;AB&#10;AB", "&#10;AB"} {
		for _, attrs := range []string{"", `trim="t"`} {
			ops := draw(attrs, str)
			if want := strings.Count(str, "AB") * len(one); len(ops) != want {
				t.Errorf("%q %s: %d outline steps, want %d", str, attrs, len(ops), want)
			}
			if x0, y0, x1, y1, ok := opsBounds(ops); !ok || x0 < -0.01 || y0 < -0.01 || x1 > 200.01 || y1 > 50.01 {
				t.Errorf("%q %s: drawn from %.2f, %.2f to %.2f, %.2f, want inside the shape", str, attrs, x0, y0, x1, y1)
			}
		}
	}
}

// TestVMLTextPath_FollowsItsShapeTypePath checks that a text path of a
// shape type other than plain text is set along the type's path: two
// subpaths an envelope its ink fills, the string not kept as text, as
// Word writes none.
func TestVMLTextPath_FollowsItsShapeTypePath(t *testing.T) {
	t.Parallel()
	// A path that rises from the left to the right edge: the top edge
	// from (0, 10800) to (21600, 0), the bottom one the box's.
	src := `<w:p><w:r><w:pict><v:shapetype id="_x0000_t172" coordsize="21600,21600" o:spt="172" path="m0,10800l21600,0m0,21600l21600,21600e"><v:path textpathok="t"/><v:textpath on="t" fitshape="t"/></v:shapetype>` +
		`<v:shape id="w" type="#_x0000_t172" style="width:200pt;height:50pt" fillcolor="red" stroked="f">` +
		`<v:textpath style="font-family:&quot;Test Sans&quot;" string="AB"/></v:shape></w:pict></w:r></w:p>`
	pics := find(build(t, src, nil).root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
	if len(pics) != 1 {
		t.Fatalf("%d replaced boxes, want the text path", len(pics))
	}
	var hidden bool
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Path:
				_, oy0, _, oy1, _ := opsBounds(v.Ops)
				ox0, _, ox1, _, _ := opsBounds(v.Ops)
				x0, y0, x1, y1 = min(x0, ox0), min(y0, oy0), max(x1, ox1), max(y1, oy1)
			case *typeset.Text:
				hidden = hidden || v.Invisible
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(pics[0].Picture.Vector(t.Context(), typeset.Rect{Width: 200, Height: 50}))
	if hidden {
		t.Error("the string is kept as text")
	}
	if math.Abs(x0) > 0.01 || math.Abs(x1-200) > 0.01 || math.Abs(y1-50) > 0.01 || math.Abs(y0) > 0.5 {
		t.Errorf("outlines span (%.2f, %.2f)-(%.2f, %.2f), want the envelope from the top right corner to the bottom", x0, y0, x1, y1)
	}
}

// TestVMLTextPath_TooLargeToWarp checks that a string whose warp takes more
// than its share of the memory limit is drawn straight, fitted to its shape,
// and warned of.
func TestVMLTextPath_TooLargeToWarp(t *testing.T) {
	t.Parallel()
	b := build(t, `<w:p><w:r><w:pict><v:shapetype id="_x0000_t172" coordsize="21600,21600" o:spt="172" path="m0,10800l21600,0m0,21600l21600,21600e"><v:path textpathok="t"/><v:textpath on="t" fitshape="t"/></v:shapetype>`+
		`<v:shape id="w" type="#_x0000_t172" style="width:200pt;height:50pt" fillcolor="red" stroked="f">`+
		`<v:textpath style="font-family:&quot;Test Sans&quot;" trim="t" string="`+strings.Repeat("A", 8000)+`"/></v:shape></w:pict></w:r></w:p>`, nil)
	pics := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
	if len(pics) != 1 {
		t.Fatalf("%d replaced boxes, want the text path", len(pics))
	}
	ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
	defer done()
	paths := filledPaths(pics[0].Picture.Vector(ctx, typeset.Rect{Width: 200, Height: 50}))
	if len(paths) != 1 {
		t.Fatalf("%d paths, want the text", len(paths))
	}
	if x0, y0, x1, y1, _ := opsBounds(paths[0].Ops); math.Abs(x0) > 0.01 || math.Abs(x1-200) > 0.01 || math.Abs(y0) > 0.01 || math.Abs(y1-50) > 0.01 {
		t.Errorf("outlines span (%.2f, %.2f)-(%.2f, %.2f), want the shape's box", x0, y0, x1, y1)
	}
	if !slices.ContainsFunc(b.d.warnings, func(w typeset.Warning) bool { return w.Code == warn.LimitReached }) {
		t.Errorf("warnings %v, want one of the limit", b.d.warnings)
	}
}

// TestVMLTextPath_CutPathIsReported checks that a string set along the start
// of a path of too many lines is warned of, as on a slide.
func TestVMLTextPath_CutPathIsReported(t *testing.T) {
	t.Parallel()
	b := build(t, `<w:p><w:r><w:pict><v:shapetype id="_x0000_t172" coordsize="21600,21600" o:spt="172" path="`+strings.Repeat("m0,10800l21600,0", 200)+`e"><v:path textpathok="t"/><v:textpath on="t" fitshape="t"/></v:shapetype>`+
		`<v:shape id="w" type="#_x0000_t172" style="width:200pt;height:50pt" fillcolor="red" stroked="f">`+
		`<v:textpath style="font-family:&quot;Test Sans&quot;" trim="t" string="AB"/></v:shape></w:pict></w:r></w:p>`, nil)
	pics := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
	if len(pics) != 1 {
		t.Fatalf("%d replaced boxes, want the text path", len(pics))
	}
	pics[0].Picture.Vector(t.Context(), typeset.Rect{Width: 200, Height: 50})
	if !slices.ContainsFunc(b.d.warnings, func(w typeset.Warning) bool { return w.Code == warn.LimitReached && w.Message == shape.WarpCut }) {
		t.Errorf("warnings %v, want one of the path", b.d.warnings)
	}
}
