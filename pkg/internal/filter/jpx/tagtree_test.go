package jpx

import (
	"math/rand/v2"
	"testing"
)

// newTagTree returns one tag tree over w x h leaves.
func newTagTree(w, h int) *tagTree {
	trees := newTagTrees(w, h)
	return &trees[0]
}

// randomBits supplies the bits of a generator.
type randomBits struct {
	*rand.Rand
}

func (r randomBits) bit() (int, error) {
	return r.IntN(2), nil
}

// TestTagTrees_Apart decodes the two trees of one precinct band in turn, and
// each again on its own from the same bits: a node one tree shared with the
// other, or with another level, would change an answer.
func TestTagTrees_Apart(t *testing.T) {
	t.Parallel()

	for _, size := range [][2]int{{1, 1}, {2, 1}, {1, 7}, {5, 3}, {8, 8}, {33, 2}} {
		w, h := size[0], size[1]
		pair := newTagTrees(w, h)
		alone := []*tagTree{newTagTree(w, h), newTagTree(w, h)}
		var bits, want [2]randomBits
		for i := range bits {
			bits[i] = randomBits{rand.New(rand.NewPCG(1, uint64(i)))}
			want[i] = randomBits{rand.New(rand.NewPCG(1, uint64(i)))}
		}
		for threshold := 1; threshold < 6; threshold++ {
			for y := range h {
				for x := range w {
					for i := range pair {
						v, ok, err := pair[i].decode(bits[i], x, y, threshold)
						wantV, wantOK, wantErr := alone[i].decode(want[i], x, y, threshold)
						if v != wantV || ok != wantOK || err != nil || wantErr != nil {
							t.Fatalf("%d x %d, tree %d, leaf (%d, %d) below %d = %d, %v, %v; want %d, %v, %v",
								w, h, i, x, y, threshold, v, ok, err, wantV, wantOK, wantErr)
						}
					}
				}
			}
		}
	}
}
