package content

import (
	"context"
	"errors"
	"testing"
)

// TestRepeats_Read checks that a stream is decoded twice however often it is
// read, that both readings of it reach the visit each time, that one past the
// bound is decoded at each reading, and that an error is not kept.
func TestRepeats_Read(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const stream = "q ETBT Q"
	ops, err := ParseStreamData(ctx, []byte(stream), SplitGluedOperators())
	if err != nil {
		t.Fatal(err)
	}
	both := 2 * RetainedBytes(ops)
	failed := errors.New("failed")
	for _, tc := range []struct {
		name    string
		data    string
		limit   int64
		whole   bool
		err     error
		decodes int
		visits  []int
	}{
		{"kept", stream, both, true, nil, 2, []int{3, 4}},
		{"past the bound", stream, 1, true, nil, 5, []int{3, 4}},
		{"not decoded", "", both, false, nil, 5, nil},
		{"error", "", both, false, failed, 5, nil},
		{"empty", " ", both, true, nil, 2, []int{0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := NewRepeats[int](tc.limit)
			decodes := 0
			for range 5 {
				var visits []int
				ok, err := r.Read(ctx, 7, func() ([]byte, bool, error) {
					decodes++
					return []byte(tc.data), tc.whole, tc.err
				}, func(ops []Operation) error {
					visits = append(visits, len(ops))
					return nil
				})
				if ok != tc.whole || !errors.Is(err, tc.err) {
					t.Errorf("Read = %v, %v", ok, err)
				}
				if len(visits) != len(tc.visits) || len(visits) == 2 && [2]int(visits) != [2]int(tc.visits) {
					t.Errorf("visited %v operations, want %v", visits, tc.visits)
				}
			}
			if decodes != tc.decodes {
				t.Errorf("decoded %d times, want %d", decodes, tc.decodes)
			}
		})
	}
}
