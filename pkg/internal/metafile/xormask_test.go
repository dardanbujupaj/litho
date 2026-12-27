package metafile

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestParse_FillsMaskedByXOR checks fills drawn twice under R2_XORPEN around
// a black shape: they draw once, clipped to the shape, over what lay
// beneath; steps that miss one part of it draw as copies, with a warning.
func TestParse_FillsMaskedByXOR(t *testing.T) {
	brush := func(e *emfBuilder, c uint32) *emfBuilder {
		return e.add(emrCreateBrushIndirect, uint32(1), uint32(bsSolid), c, uint32(0)).add(emrSelectObject, uint32(1))
	}
	pass := func(e *emfBuilder, colors ...uint32) {
		e.add(emrSaveDC).add(emrSetROP2, uint32(r2XorPen)).add(emrIntersectClipRect, int32(5), int32(5), int32(90), int32(90))
		for i, c := range colors {
			brush(e, c).add(emrRectangle, int32(10*i), int32(0), int32(10*i+10), int32(100))
		}
		e.add(emrRestoreDC, int32(-1))
	}
	shape := func(e *emfBuilder, c uint32) {
		brush(e, c).add(emrRectangle, int32(5), int32(20), int32(15), int32(80))
	}
	for name, tc := range map[string]struct {
		steps func(e *emfBuilder)
		want  bool
	}{
		"masked":        {func(e *emfBuilder) { pass(e, 0xFF, 0xFF00); shape(e, 0); pass(e, 0xFF, 0xFF00) }, true},
		"another color": {func(e *emfBuilder) { pass(e, 0xFF, 0xFF00); shape(e, 0); pass(e, 0xFF, 0xFF01) }, false},
		"no shape":      {func(e *emfBuilder) { pass(e, 0xFF, 0xFF00); pass(e, 0xFF, 0xFF00) }, false},
		"red shape":     {func(e *emfBuilder) { pass(e, 0xFF, 0xFF00); shape(e, 0xFF); pass(e, 0xFF, 0xFF00) }, false},
		"one pass":      {func(e *emfBuilder) { pass(e, 0xFF, 0xFF00); shape(e, 0) }, false},
		"a line between": {func(e *emfBuilder) {
			pass(e, 0xFF, 0xFF00)
			shape(e, 0)
			e.add(emrSelectObject, uint32(0x80000007)).add(emrMoveToEx, int32(0), int32(0)).add(emrLineTo, int32(9), int32(9)).add(emrSelectObject, uint32(0x80000008))
			pass(e, 0xFF, 0xFF00)
		}, false},
	} {
		e := newEMF(100, 100).add(emrSelectObject, uint32(0x80000008))
		brush(e, 0xFF0000).add(emrRectangle, int32(0), int32(0), int32(3), int32(3))
		tc.steps(e)
		pic := parseOK(t, e.bytes())
		warned := false
		for _, w := range pic.Warnings() {
			warned = warned || strings.Contains(w.Message, "raster operation 7")
		}
		if warned == tc.want {
			t.Errorf("%s: warnings %v", name, pic.Warnings())
		}
		var fills int
		var masked *typeset.Group
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Path:
					fills++
				case *typeset.Group:
					if v.Clip != nil && len(v.Clip.Ops) > 0 && v.Clip.Ops[0].P[0].Y == 20 {
						masked = v
					}
					walk(v.Content)
				}
			}
		}
		walk(pic.frags)
		if !tc.want {
			if masked != nil {
				t.Errorf("%s: clipped to the shape", name)
			}
			continue
		}
		if masked == nil || len(masked.Content) != 2 || fills != 3 {
			t.Errorf("%s: %d paths, group %+v, want the first rectangle and two fills clipped to the shape", name, fills, masked)
		}
	}
}
