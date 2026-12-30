package typeset

import (
	"runtime"
	"testing"
)

// TestContentCost_CoversSmallLeaves holds [ContentCost] to what fragments
// with little beside their structs hold on the heap: a filled path of one
// operator, and a run outlined with a pen of its own.
func TestContentCost_CoversSmallLeaves(t *testing.T) {
	const n = 20_000
	face := &Face{Key: "f"}
	red := Color{R: 1, A: 1}
	for name, mk := range map[string]func(i int) Fragment{
		"filled points": func(i int) Fragment {
			return &Path{Ops: []PathOp{{Kind: MoveTo, P: [3]Point{{X: float64(i)}}}}, Fill: &Fill{Color: red}}
		},
		"outlined runs": func(i int) Fragment {
			return &Text{Face: face, Size: 10, Color: red, Glyphs: make([]Glyph, 1), Outline: &Stroke{Color: red, Width: 1, Dash: []float64{1, 2, 3, 4}}}
		},
	} {
		before := liveHeap()
		content := make([]Fragment, 0, n)
		for i := range n {
			content = append(content, mk(i))
		}
		held := liveHeap() - before
		if cost := ContentCost(content) + TextHeld(&Page{Content: content}); held/n > cost/n {
			t.Errorf("%s: %d bytes a fragment, past the %d charged", name, held/n, cost/n)
		}
		runtime.KeepAlive(content)
	}
}
