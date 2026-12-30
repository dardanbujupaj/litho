package csv

import (
	"fmt"
	"testing"
)

// TestColumns_LongestString checks the string a column is measured by: a
// text's longest line, the first of the longest, and a value in the format
// the first four rows give, whatever row they come after.
func TestColumns_LongestString(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields []string
		want   string
	}{
		{"longest line", []string{"a\nlonger\nbc", "short"}, "longer"},
		{"first of the longest", []string{"abc", "xyz", "", "", "", "ijk"}, "abc"},
		{"past the first rows", []string{"a", "b", "c", "d", "e", "the longest one"}, "the longest one"},
		{"surrogate pairs", []string{"\u4e00\u4e00\u4e00", "\U0001F600", "abcd"}, "abcd"},
		{"values in the format of the first rows", []string{"Cost", "$1", "x", "y", "z", "1234567"}, display(detect("$1", 2026).kind, 1234567)},
	} {
		c := newColumns()
		for row, f := range tc.fields {
			if f != "" {
				c.add(0, row, f, detect(f, 2026))
			}
		}
		c.list[0].settle(c.show)
		if got := c.list[0].best; got != tc.want {
			t.Errorf("%s: measured by %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestColumns_KeepNoField checks that the tracker keeps no field past the
// first rows, however many the file holds.
func TestColumns_KeepNoField(t *testing.T) {
	c := newColumns()
	fields := make([]string, 1000)
	for i := range fields {
		fields[i] = fmt.Sprint("field ", i)
	}
	add := func() {
		for i, f := range fields {
			c.add(0, headRows+i, f, detected{})
		}
	}
	add()
	if n := testing.AllocsPerRun(10, add); n != 0 {
		t.Errorf("%v allocations for %d more fields, want none", n, len(fields))
	}
	if c.list[0].first != nil {
		t.Errorf("%d fields kept, want none", len(c.list[0].first))
	}
}
