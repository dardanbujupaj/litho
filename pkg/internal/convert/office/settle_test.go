package office

import (
	"errors"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestSettle_UntilEveryPartHolds lays a document out until none of its parts
// decides otherwise than the layout drew, those an earlier one moves again
// included, and names the parts the last layout leaves open.
func TestSettle_UntilEveryPartHolds(t *testing.T) {
	// part is settled once the layouts numbered in moves are past.
	for _, tc := range []struct {
		name    string
		moves   map[string][]int
		layouts int
		open    []string
	}{
		{"none", nil, 1, nil},
		{"one", map[string][]int{"a": {1, 2}}, 3, nil},
		{"a part moved by a later one", map[string][]int{"a": {1, 3}, "b": {2}}, 4, nil},
		{"never", map[string][]int{"a": {1, 2, 3, 4, 5, 6, 7}, "b": {1}}, MaxLayouts, []string{"a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, taken, want := 0, 0, 0
			var parts []Settling
			for _, name := range []string{"a", "b"} {
				for _, m := range tc.moves[name] {
					if m < MaxLayouts {
						want++
					}
				}
				parts = append(parts, Settling{Message: name, Next: func(*layout.Result) func() {
					if !slices.Contains(tc.moves[name], n) {
						return nil
					}
					return func() { taken++ }
				}})
			}
			res, open, err := Settle(func() (*layout.Result, error) { n++; return &layout.Result{}, nil }, parts...)
			if err != nil || res == nil || n != tc.layouts || !slices.Equal(open, tc.open) || taken != want {
				t.Errorf("%d layouts, open %q, %d taken, %v; want %d, %q, %d", n, open, taken, err, tc.layouts, tc.open, want)
			}
		})
	}
	failed := errors.New("failed")
	if res, _, err := Settle(func() (*layout.Result, error) { return nil, failed }); res != nil || !errors.Is(err, failed) {
		t.Errorf("a layout that fails returns %v, %v", res, err)
	}
}

// TestRunningHeads_KeepRoom keeps the room of both pages a heading moves
// between, which the header of each then shows at its larger height.
func TestRunningHeads_KeepRoom(t *testing.T) {
	var h RunningHeads
	tall := [2]float64{40, 0}
	layouts := 1
	for ; layouts <= MaxLayouts; layouts++ {
		h.Reset()
		// The heading sits on page 1 unless its header has room there: it is
		// then on page 2.
		page := 1
		if _, ok := h.Room(1); ok {
			page = 2
		}
		h.Draw(page, tall)
		take := h.Next()
		if take == nil {
			break
		}
		take()
	}
	if layouts > MaxLayouts {
		t.Fatal("the rooms never settle")
	}
	for page := 1; page <= 2; page++ {
		if r, _ := h.Room(page); r != tall {
			t.Errorf("page %d keeps %v, want %v", page, r, tall)
		}
	}
}
