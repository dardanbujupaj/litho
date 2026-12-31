package jpx

import (
	"context"
	"testing"
	"time"
)

// TestProgression_EmptyComponents checks that a volume over components
// without a precinct costs next to nothing: a walk takes no step for them, so
// maxSkips does not bound it.
func TestProgression_EmptyComponents(t *testing.T) {
	t.Parallel()

	comps := make([]tileComponent, maxComponents)
	empty := make([]resolution, maxLevels+1)
	for c := range comps {
		comps[c].resolutions = empty
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	w := &progression{ctx: ctx, comps: comps, maxSkips: maxSkips}
	for order := orderLRCP; order <= orderCPRL; order++ {
		for range 2000 {
			v := progressionChange{layerEnd: 65535, resEnd: maxLevels + 1, compEnd: maxComponents, order: order}
			if err := w.run(v); err != nil {
				t.Fatalf("order %d: %v", order, err)
			}
		}
	}
}
