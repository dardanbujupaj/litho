package svg

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// drawnPaths returns the paths the drawing src paints, and how many of them
// are the same one again.
func drawnPaths(t *testing.T, src string) (paths, again int) {
	t.Helper()
	seen := map[*typeset.Path]bool{}
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch f := f.(type) {
			case *typeset.Group:
				if f.Transparency != nil && f.Transparency.Mask != nil {
					walk(f.Transparency.Mask.Content)
				}
				walk(f.Content)
			case *typeset.Path:
				paths++
				if seen[f] {
					again++
				}
				seen[f] = true
				if f.Fill != nil && f.Fill.Tiling != nil {
					walk(f.Fill.Tiling.Content)
				}
			}
		}
	}
	walk(parse(t, src).Draw(context.Background(), typeset.Rect{Width: 75, Height: 75}))
	return paths, again
}

// TestContent_DrawnOnce locks that the content of a marker, a pattern and a
// mask is drawn once for the vertices and the shapes that use it, and again
// where a use changes it.
func TestContent_DrawnOnce(t *testing.T) {
	steps := strings.Repeat("h1v1", 10)
	var nested strings.Builder
	for i := range 3 {
		fmt.Fprintf(&nested, `<marker id="n%d"><path d="M0 0%s" marker-mid="url(#n%d)"/></marker>`, i+1, steps, i)
	}
	tests := []struct {
		name, src    string
		paths, again int
	}{
		{
			"markers", `<marker id="m" orient="auto"><path d="M0 0h1v1z"/></marker><path d="M0 0` + steps + `" fill="none" style="marker:url(#m)"/>`,
			21, 20,
		},
		{
			// 19 vertices of 19 vertices: each marker's path is drawn once.
			"markers of markers", nested.String() + `<path d="M0 0` + steps + `" marker-mid="url(#n3)"/>`,
			1 + 19 + 19*19 + 19*19*19, 18 + 19*19 - 1 + 19*19*19 - 1,
		},
		{
			"markers of two widths", `<marker id="m"><path d="M0 0h1v1z"/></marker><g fill="none" stroke="red"><path d="M0 0h9" marker-end="url(#m)"/><path d="M0 0h9" stroke-width="2" marker-end="url(#m)"/></g>`,
			4, 1,
		},
		{
			"a stroke in the host's units", `<marker id="m" orient="auto"><path d="M0 0h1" stroke="red" vector-effect="non-scaling-stroke"/></marker><path d="M0 0h9v9" fill="none" style="marker:url(#m)"/>`,
			3, 0,
		},
		{
			"patterns", `<pattern id="p" width="4" height="4" patternUnits="userSpaceOnUse"><path d="M0 0h1v1z"/></pattern><g fill="url(#p)"><rect width="9" height="9"/><rect x="20" width="20" height="9"/></g>`,
			4, 1,
		},
		{
			"patterns of the box", `<pattern id="p" width="1" height="1" patternContentUnits="objectBoundingBox"><path d="M0 0h.1v.1z"/></pattern><g fill="url(#p)"><rect width="9" height="9"/><rect x="20" width="20" height="9"/></g>`,
			4, 0,
		},
		{
			"masks", `<mask id="k"><path d="M0 0h99v99z" fill="white"/></mask><rect width="9" height="9" mask="url(#k)"/><rect x="20" width="20" height="9" mask="url(#k)"/>`,
			4, 1,
		},
		{
			// In the use, x is being drawn, and the marker leaves it out.
			"a marker that leads back", `<marker id="m"><use href="#x"/></marker><defs><path id="x" d="M0 0h9" stroke="red" fill="none" marker-end="url(#m)"/></defs><path d="M0 0h9" stroke="red" fill="none" marker-end="url(#m)"/><use href="#x"/>`,
			3, 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths, again := drawnPaths(t, `<svg width="100" height="100">`+tt.src+`</svg>`)
			if paths != tt.paths || again != tt.again {
				t.Errorf("%d paths, %d of them drawn before, want %d and %d", paths, again, tt.paths, tt.again)
			}
		})
	}
}
