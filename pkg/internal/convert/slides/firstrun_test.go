package slides

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
)

// TestDrawnMetrics_FirstRunAlone checks that the first run of a paragraph,
// measured by itself, does not take the height of the runs after it.
func TestDrawnMetrics_FirstRunAlone(t *testing.T) {
	st := RunStyle{Families: []string{"Built Sans"}, Size: 20}
	runs := []Run{{Text: "Latin", Style: st}, {Text: "tall", Style: st}}
	b := &builder{ctx: t.Context(), doc: deck(), fonts: builtFonts(t), metrics: map[string]faceEntry{}}
	b.own = map[*Run]ownBounds{&runs[1]: {em: text.Metrics{Ascent: 2, Descent: 1}, ok: true}}
	ts := b.textStyle(&st, 1)
	all, _ := b.drawnMetrics(runs, ts, 1, nil, nil)
	first, _ := b.drawnMetrics(runs[:1], ts, 1, nil, nil)
	if !(first.Ascent+first.Descent < all.Ascent+all.Descent) {
		t.Errorf("the first run is %+v, the paragraph %+v", first, all)
	}
}
