package layout

import (
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// TestNextStop_ManyStops checks that a tab over a long list of stops goes
// where it goes over the same stops walked one by one.
func TestNextStop_ManyStops(t *testing.T) {
	t.Parallel()
	st := css.Initial()
	st.TabSize = css.Pts(36)
	for i := range 3 * manyStops {
		st.TabStops = append(st.TabStops, css.TabStop{Pos: float64(i/2) * 5})
	}
	walked := *st
	walked.TabStops = append([]css.TabStop{{Pos: -1}}, st.TabStops...)
	e := &engine{}
	if !e.sortedStops(st.TabStops) || e.sortedStops(walked.TabStops) {
		t.Fatal("want the first list alone searched by halves")
	}
	for at := 0.0; at < 600; at += 2.5 {
		got, custom, ok := e.nextStop(&box{st: st}, at)
		want, wantCustom, wantOK := e.nextStop(&box{st: &walked}, at)
		if got != want || custom != wantCustom || ok != wantOK {
			t.Errorf("at %v: %+v, %v, want %+v, %v", at, got, ok, want, wantOK)
		}
	}
}

// TestNextStop_ManyTabs checks that the tabs of a block do not each walk all
// its stops: a deck repeats both by thousands.
func TestNextStop_ManyTabs(t *testing.T) {
	st := css.Initial()
	st.TabSize = css.Pts(36)
	const stops, tabs = 200_000, 40_000
	for i := range stops {
		st.TabStops = append(st.TabStops, css.TabStop{Pos: float64(i)})
	}
	e, root := &engine{}, &box{st: st}
	start := time.Now()
	for i := range tabs {
		if got, _, ok := e.nextStop(root, stops-2); !ok || got.Pos != stops-1 {
			t.Fatalf("tab %d goes to %+v, %v, want the last stop", i, got, ok)
		}
		if took := time.Since(start); took > testlimit.Duration(time.Second) {
			t.Fatalf("%d tabs took %v", i+1, took)
		}
	}
}
