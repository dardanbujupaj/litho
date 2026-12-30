package mutations

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/fieldname"
)

// TestNameIndexFindsWhatAScanFinds pins that the index hands a search every
// field a scan of the array would follow, in the array's order and once, over
// random names that hold periods and empty names, and that the last partial
// name finds every widget of a name.
func TestNameIndexFindsWhatAScanFinds(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	pieces := []string{"", "a", "b", "ab", "a.b", ".", "aa", "b.", "é"}
	random := func() string { return pieces[rng.IntN(len(pieces))] }
	for range 2000 {
		var parts []string
		for range 1 + rng.IntN(3) {
			parts = append(parts, random())
		}
		name := strings.Join(parts, ".")
		target := fieldname.NewTargets(name)

		var fields, leaves nameIndex
		var followed, named []int
		for i := range rng.IntN(12) {
			partial := random()
			fields.add(partial)
			if c := target.Child(target.Root(), partial); target.Equal(c) || target.Below(c) {
				followed = append(followed, i)
			}
			place := (*fieldname.Path)(nil).Child(random()).Child(partial)
			leaves.add(place.Partial())
			if target.Match().Equal(place) {
				named = append(named, i)
			}
		}
		for _, tc := range []struct {
			what string
			got  []int
			want []int
		}{
			{"fields", fields.named(leadingPieces(name)), followed},
			{"widgets", leaves.named(trailingPieces(name)), named},
		} {
			if !slices.IsSorted(tc.got) || len(slices.Compact(slices.Clone(tc.got))) != len(tc.got) {
				t.Fatalf("%s of %q: %v is out of order or repeats", tc.what, name, tc.got)
			}
			for _, i := range tc.want {
				if !slices.Contains(tc.got, i) {
					t.Fatalf("%s of %q: %v lacks %d, want %v", tc.what, name, tc.got, i, tc.want)
				}
			}
		}
	}
}
