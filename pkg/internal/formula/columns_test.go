package formula

import (
	"math/rand"
	"testing"
)

// TestColumns_FindTheSlotsATableLeavesFree places cells of random spans where
// a grid with a mark in every slot they cover puts them.
func TestColumns_FindTheSlotsATableLeavesFree(t *testing.T) {
	t.Parallel()
	const rows = 40
	for seed := range int64(50) {
		rnd := rand.New(rand.NewSource(seed)) //nolint:gosec // a test's cells
		var c columns
		grid := map[[2]int]bool{}
		for row := range rows {
			col := 0
			for range rnd.Intn(8) {
				want := col
				for grid[[2]int{row, want}] {
					want++
				}
				if col = c.free(int32(row), col); col != want {
					t.Fatalf("seed %d, row %d: column %d is free first, want %d", seed, row, col, want)
				}
				w, h := 1+rnd.Intn(5), 1+rnd.Intn(rows-row)
				c.grow(c.grown(col + w))
				c.take(col, col+w, int32(row+h))
				for k := range w * h {
					grid[[2]int{row + k/w, col + k%w}] = true
				}
				col += w
			}
		}
	}
}

// TestColumns_CostFollowsTheCells marks and finds the columns of cells laid
// over one another in steps that follow their count, however many slots they
// span: odd columns taken for every row, then a cell of 1,000 columns and
// every row left in the first free column of each row.
func TestColumns_CostFollowsTheCells(t *testing.T) {
	t.Parallel()
	steps := func(n int) int {
		var c columns
		c.grow(c.grown(2*n + 1000))
		for col := range n {
			c.take(2*col+1, 2*col+2, int32(n))
		}
		for row := range n {
			at := c.free(int32(row), 0)
			c.grow(c.grown(at + 1000))
			c.take(at, at+1000, int32(n))
		}
		return c.steps
	}
	if a, b := steps(1000), steps(4000); b > 6*a {
		t.Errorf("%d steps for 1,000 rows, %d for 4,000", a, b)
	}
}
