package html

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestCull_BoundsAPathWithoutAllocating locks that the bounds of a path are
// read in place: every path of every page is measured.
func TestCull_BoundsAPathWithoutAllocating(t *testing.T) {
	ops := make([]typeset.PathOp, 0, 1000)
	ops = append(ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 5, Y: 7}}})
	for i := range 998 {
		v := float64(i)
		ops = append(ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: v, Y: -3}, {X: v, Y: 2 * v}, {X: 10, Y: 10}}})
	}
	ops = append(ops, typeset.PathOp{Kind: typeset.ClosePath})
	m := typeset.Matrix{A: 2, D: 2, E: 1}
	if n := testing.AllocsPerRun(10, func() { opsArea(ops, m, 1) }); n != 0 {
		t.Errorf("%v allocations, want none", n)
	}
	if got, ok := opsArea(ops, m, 1); !ok || got != (area{-1, -8, 1997, 3990}) {
		t.Errorf("area %+v %v", got, ok)
	}
	if _, ok := opsArea(ops[len(ops)-1:], m, 1); ok {
		t.Error("a path of no point has an area")
	}
}
