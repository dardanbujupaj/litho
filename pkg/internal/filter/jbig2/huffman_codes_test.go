package jbig2

// codes ranges over the lengths, each with a map from its codes to their
// lines: the assignment that decode follows without storing it.
func (t *huffTable) codes(yield func(int, map[uint32]int) bool) {
	var first int64
	at := 0
	for length := 1; length <= maxPrefixLen; length++ {
		first = (first + int64(t.count[length-1])) << 1
		m := make(map[uint32]int, t.count[length])
		for k := range t.count[length] {
			m[uint32(first+int64(k))] = int(t.order[at]) //nolint:gosec // code < 1<<length
			at++
		}
		if !yield(length, m) {
			return
		}
	}
}
