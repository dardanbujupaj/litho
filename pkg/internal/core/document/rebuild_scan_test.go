package document

import (
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestNextObjHeaderMatchesExpression holds [nextObjHeader] to the regular
// expression it stands for, on random chunks made of the pieces a header is
// made of and of what may break one.
func TestNextObjHeaderMatchesExpression(t *testing.T) {
	re := regexp.MustCompile(`(\d+)\s+(\d+)\s+obj\b`)
	pieces := []string{
		"0", "1", "9", "12", " ", " ", "\t", "\n", "\f", "\r", "\v", "\x00",
		"obj", "obj", " obj", "0 0 obj", "ob", "bj", "o", "j", "x", "A", "Z",
		"_", ".", "/", "<", "\x80", "\xc3", "\xa9", "\u00a0",
	}
	rng := rand.New(rand.NewPCG(1, 2))

	var b strings.Builder
	found := 0
	for range 20000 {
		b.Reset()
		for range rng.IntN(40) {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		chunk := []byte(b.String())

		var got [][]int
		for m, ok := nextObjHeader(chunk, 0); ok; m, ok = nextObjHeader(chunk, m[1]) {
			got = append(got, m[:])
		}
		want := re.FindAllSubmatchIndex(chunk, -1)
		if !slices.EqualFunc(got, want, slices.Equal[[]int]) {
			t.Fatalf("nextObjHeader on %q = %v, the expression matches %v", chunk, got, want)
		}
		found += len(want)
	}
	if found < 1000 {
		t.Fatalf("the chunks held %d headers, too few to compare", found)
	}
}
