package ods

import "testing"

// TestAddMatrix_CostFollowsTheFormulas locks that the range of an array
// formula writes a few entries however many columns it covers, so a row of
// formulas each over the whole sheet costs what its file holds, and that
// inMatrix still tells every cell of every range.
func TestAddMatrix_CostFollowsTheFormulas(t *testing.T) {
	ts := &tableState{row: 3}
	for col := range maxColumns {
		ts.addMatrix(col, maxColumns-col, 2)
	}
	if n := len(ts.matrixEnd); n > 2*maxColumns {
		t.Errorf("entries = %d, want at most %d", n, 2*maxColumns)
	}
	ts = &tableState{}
	ts.addMatrix(1, maxColumns-2, 5)
	if n := len(ts.matrixEnd); n > 28 {
		t.Errorf("entries of one range = %d, want at most 28", n)
	}
	ts.row = 2
	ts.addMatrix(0, 3, 10)
	for _, c := range []struct {
		row, col int
		want     bool
	}{
		{0, 0, true},
		{0, maxColumns - 2, true},
		{0, maxColumns - 1, false},
		{4, 3, true},
		{5, 3, false},
		{11, 2, true},
		{11, 3, false},
		{12, 0, false},
	} {
		if got := ts.inMatrix(c.row, c.col); got != c.want {
			t.Errorf("inMatrix(%d, %d) = %v, want %v", c.row, c.col, got, c.want)
		}
	}
}
