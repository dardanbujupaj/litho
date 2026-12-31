package html

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// pickScan is [pick] by a walk over every assignment, the reading of CSS
// GCPM 3, 1.1.2 the page index stands for.
func pickScan(list []assignment, placed map[string]typeset.Dest, name string, p css.PagePick, index int, top float64) (assignment, bool) {
	var entry, first, last *assignment
	for i := range list {
		a := &list[i]
		d, ok := placed[a.id]
		switch {
		case a.name != name || !ok:
		case d.Page-1 < index:
			entry = a
		case d.Page-1 == index:
			if first == nil {
				first = a
			}
			last = a
		}
	}
	shown := entry
	switch {
	case first == nil:
	case p == css.PickFirstExcept:
		return assignment{}, false
	case p == css.PickLast:
		shown = last
	case p != css.PickStart || placed[first.id].Y <= top+first.lead+pageTopSlack:
		shown = first
	}
	if shown == nil {
		return assignment{}, false
	}
	return *shown, true
}

// TestPick_ReadsThePagesInAnyOrder locks what a page-margin box shows of
// assignments whose pages are not in document order, some on no page.
func TestPick_ReadsThePagesInAnyOrder(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		var list []assignment
		placed := map[string]typeset.Dest{}
		for i := range rnd.IntN(12) {
			id := fmt.Sprint(i)
			list = append(list, assignment{name: string(rune('a' + rnd.IntN(2))), id: id, value: id})
			if rnd.IntN(5) > 0 {
				placed[id] = typeset.Dest{Page: 1 + rnd.IntN(5), Y: float64(rnd.IntN(2) * 50)}
			}
		}
		g := gcpmState{strings: list, running: list}
		g.place(placed)
		for _, name := range []string{"a", "b", "c"} {
			for index := range 7 {
				for _, p := range []css.PagePick{css.PickFirst, css.PickStart, css.PickLast, css.PickFirstExcept} {
					want, wantOK := pickScan(list, placed, name, p, index, 10)
					if got, ok := g.namedString(name, p, index, 10, nil); got != want || ok != wantOK {
						t.Fatalf("string %s, page %d, pick %v: %v %v, want %v %v", name, index, p, got.value, ok, want.value, wantOK)
					}
					if got, ok := g.runningElement(name, p, index, 10); got != want || ok != wantOK {
						t.Fatalf("element %s, page %d, pick %v: %v %v, want %v %v", name, index, p, got.value, ok, want.value, wantOK)
					}
				}
			}
		}
	}
}
