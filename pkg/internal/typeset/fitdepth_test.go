package typeset

import (
	"math"
	"testing"
)

// TestFitDepth locks the groups past the room set beside the one that held
// them: every fragment stays, in order, where the nested groups put it, and
// only a lost clip, blend mode or transparency group is reported.
func TestFitDepth(t *testing.T) {
	t.Parallel()
	leaf := func(x float64) Fragment {
		return &Path{Ops: []PathOp{{Kind: MoveTo, P: [3]Point{{X: x}}}}}
	}
	scaled := func(k float64, content ...Fragment) *Group {
		return &Group{Transform: Matrix{A: k, D: k, E: 1}, Opacity: 1, Content: content}
	}
	clip := &Path{Ops: square()}
	for name, tc := range map[string]struct {
		in    []Fragment
		room  int
		lossy bool
		// want is where each leaf's point stands on the page.
		want []float64
	}{
		"within the room":      {[]Fragment{scaled(2, scaled(3, leaf(1)))}, 2, false, []float64{9}},
		"transforms composed":  {[]Fragment{scaled(2, leaf(1), scaled(3, leaf(1), scaled(5, leaf(1))), leaf(2))}, 1, false, []float64{3, 9, 39, 5}},
		"plain groups dropped": {[]Fragment{&Group{Clip: clip, Opacity: 1, Content: []Fragment{&Group{Opacity: 1, Content: []Fragment{leaf(4)}}}}}, 1, false, []float64{4}},
		"clip lost":            {[]Fragment{&Group{Clip: clip, Opacity: 1, Content: []Fragment{scaled(2, leaf(4))}}}, 1, true, []float64{9}},
		"group lost":           {[]Fragment{&Group{Transparency: &TransparencyGroup{}, Opacity: 0.5, Content: []Fragment{scaled(2, leaf(4))}}}, 1, true, []float64{9}},
		"outer levels kept":    {[]Fragment{&Group{Clip: clip, Opacity: 1, Content: []Fragment{scaled(2, scaled(3, leaf(1)))}}}, 2, false, []float64{9}},
	} {
		got, lossy := FitDepth(tc.in, tc.room)
		if d := groupDepth(got); d > tc.room || lossy != tc.lossy {
			t.Errorf("%s: %d deep, lossy %v, want at most %d and %v", name, d, lossy, tc.room, tc.lossy)
		}
		var at []float64
		var walk func([]Fragment, float64, float64)
		walk = func(frags []Fragment, k, e float64) {
			for _, f := range frags {
				switch v := f.(type) {
				case *Path:
					at = append(at, v.Ops[0].P[0].X*k+e)
				case *Group:
					m := v.Transform
					if m == (Matrix{}) {
						m = Identity
					}
					walk(v.Content, m.A*k, m.E*k+e)
				}
			}
		}
		walk(got, 1, 0)
		if len(at) != len(tc.want) {
			t.Fatalf("%s: %d leaves, want %d", name, len(at), len(tc.want))
		}
		for i := range at {
			if math.Abs(at[i]-tc.want[i]) > 1e-9 {
				t.Errorf("%s: leaf %d at %v, want %v", name, i, at[i], tc.want[i])
			}
		}
	}
}
