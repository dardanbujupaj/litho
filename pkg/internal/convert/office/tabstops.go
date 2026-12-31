package office

import (
	"cmp"
	"math"
	"slices"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// longTabStops is how many tab stops the cost of a computed style
// ([limits.StyleCost]) covers: a longer list is charged for what it holds.
const longTabStops = 64

// TabStops keeps the long lists of tab stops of a text document, each once:
// every paragraph makes a list, and those of one paragraph style are equal.
//
// A TabStops is not safe for concurrent use.
type TabStops struct {
	long map[uint64][][]css.TabStop
}

// Sort puts stops in the order of their positions, equal ones once, and
// returns them, or the equal list t keeps. A list of more than [longTabStops] is charged to mem
// when t first keeps it; Sort returns the refusal, which ends the
// conversion. It sorts stops in place. A list longer than [longTabStops] that
// it returns may be shared: the caller does not change it.
func (t *TabStops) Sort(mem *limits.Budget, stops []css.TabStop) ([]css.TabStop, error) {
	slices.SortStableFunc(stops, func(a, b css.TabStop) int { return cmp.Compare(a.Pos, b.Pos) })
	stops = slices.Compact(stops)
	if len(stops) <= longTabStops {
		return stops, nil
	}
	h := uint64(len(stops))
	for _, s := range stops {
		h = (h ^ math.Float64bits(s.Pos) ^ uint64(s.Align)<<8 ^ uint64(s.Leader)) * 0x100000001b3
		h ^= h >> 29
	}
	for _, kept := range t.long[h] {
		if slices.Equal(kept, stops) {
			return kept, nil
		}
	}
	if err := mem.ChargeUnits(int64(cap(stops)), int64(unsafe.Sizeof(css.TabStop{})), "tab stops"); err != nil {
		return nil, err
	}
	if t.long == nil {
		t.long = map[uint64][][]css.TabStop{}
	}
	t.long[h] = append(t.long[h], stops)
	return stops, nil
}
