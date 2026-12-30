package css

import (
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// layerDecl is a declaration of a random cascade: the position of its layer, the
// unlayered declarations coming last, and its value, 0 for revert-layer.
type layerDecl struct {
	layer     int
	important bool
	value     int
}

// rolledBack returns the value the last of decls, in cascade order, gives, 0 for
// none: a revert-layer drops the declarations of its layer, and an important one
// those between too (CSS Cascade 5, 7.3.5).
func rolledBack(decls []layerDecl) int {
	if len(decls) == 0 {
		return 0
	}
	last := decls[len(decls)-1]
	if last.value != 0 {
		return last.value
	}
	return rolledBack(decls[:slices.IndexFunc(decls, func(d layerDecl) bool { return d.layer >= last.layer || d.important })])
}

// TestRevertLayer_RollsBackLayers compares random cascades of layers, some of
// them important, with the definition of revert-layer.
func TestRevertLayer_RollsBackLayers(t *testing.T) {
	t.Parallel()
	const layers = 5
	rnd := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // a fixed sequence, for a test that repeats itself
	for range 300 {
		var decls []layerDecl
		var css strings.Builder
		css.WriteString("@layer l0, l1, l2, l3, l4;")
		for i := range 1 + rnd.IntN(12) {
			d := layerDecl{layer: rnd.IntN(layers + 1), important: rnd.IntN(3) == 0, value: i + 1}
			value := fmt.Sprintf("%dpt", d.value)
			if rnd.IntN(2) == 0 {
				d.value, value = 0, "revert-layer"
			}
			if d.important {
				value += " !important"
			}
			rule := fmt.Sprintf("p{margin-left:%s}", value)
			if d.layer < layers {
				rule = fmt.Sprintf("@layer l%d{%s}", d.layer, rule)
			}
			css.WriteString(rule)
			decls = append(decls, d)
		}
		slices.SortStableFunc(decls, func(a, b layerDecl) int {
			switch {
			case a.important != b.important && a.important:
				return 1
			case a.important != b.important:
				return -1
			case a.important:
				return b.layer - a.layer
			}
			return a.layer - b.layer
		})
		if got, want := compute(t, "<p id=t>a", css.String()).of("t").Margin[Left].Value, float64(rolledBack(decls)); !near(got, want) {
			t.Fatalf("%s: margin-left %vpt, want %v", css.String(), got, want)
		}
	}
}

// TestRevertLayer_CostsTheDeclarations bounds what a cascade of many layers
// allocates for a revert-layer: a few values for each declaration, not the
// whole cascade for each layer. It is not parallel: it counts what the process
// allocates.
func TestRevertLayer_CostsTheDeclarations(t *testing.T) { //nolint:paralleltest // see above
	const layers = 2000
	r := NewResolver(a4, []Sheet{{Sheet: mustParse(t, strings.Repeat("@layer{p{color:red}}", layers)+"@layer{p{color:revert-layer}}"), Origin: Author}})
	doc := parseHTML(t, "<p>a")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := r.Compute(context.Background(), doc, ComputeOptions{}); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 1000*layers {
		t.Errorf("%d bytes for %d layers, want at most 1000 each", got, layers)
	}
}
