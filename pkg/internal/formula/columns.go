package formula

// columns holds, for each column of a table laid out row by row, the row from
// which it is free: a cell that spans rows takes its columns until the row
// after its last. It is a tree of minimums over the columns, so that a cell
// finds the next free column past any number of taken ones in the logarithm of
// their count, and a cell of 65,534 rows is one mark a column.
//
// The leaves of least, its second half, are the columns. A node above them
// holds the least row from which a column under it is free, or a later one its
// parent knows of.
type columns struct {
	least []int32
	// steps counts the nodes visited, which tests bound.
	steps int
}

// room returns how many columns the tree has leaves for.
func (c *columns) room() int { return len(c.least) / 2 }

// grown returns the room a tree of at least n columns has: a power of two.
func (c *columns) grown(n int) int {
	r := max(c.room(), 8)
	for r < n {
		r *= 2 // fits int: under twice n, the columns of cells in memory
	}
	return r
}

// grow makes room for n columns, a power of two, the new ones free.
func (c *columns) grow(n int) {
	for c.room() < n {
		old := c.least
		c.least = make([]int32, max(2*len(old), 2))
		// The old tree is the left child of the new root, each of its levels
		// the first half of the level below.
		for lo := 1; lo < len(old); lo *= 2 {
			copy(c.least[2*lo:], old[lo:2*lo])
		}
	}
}

// free returns the first column from col on that is free in row, one past the
// tree's room when every column in it is taken.
func (c *columns) free(row int32, col int) int {
	if col >= c.room() {
		return col
	}
	if at := c.find(1, 0, c.room(), row, col); at >= 0 {
		return at
	}
	return c.room()
}

// find returns the first column free in row from col on among the size columns
// from lo on that node holds, -1 for none.
func (c *columns) find(node, lo, size int, row int32, col int) int {
	c.steps++
	switch {
	case lo+size <= col || c.least[node] > row:
		return -1
	case size == 1:
		return lo
	}
	if at := c.find(2*node, lo, size/2, row, col); at >= 0 {
		return at
	}
	return c.find(2*node+1, lo+size/2, size/2, row, col)
}

// take takes the columns from col to end until the row until; they stay taken
// longer where another cell takes them longer. The tree has room for them.
func (c *columns) take(col, end int, until int32) {
	c.mark(1, 0, c.room(), col, end, until)
}

// mark is take over the size columns from lo on that node holds.
func (c *columns) mark(node, lo, size, col, end int, until int32) {
	c.steps++
	switch {
	case lo+size <= col || lo >= end:
		return
	case col <= lo && lo+size <= end:
		c.least[node] = max(c.least[node], until)
		return
	}
	c.mark(2*node, lo, size/2, col, end, until)
	c.mark(2*node+1, lo+size/2, size/2, col, end, until)
	c.least[node] = max(c.least[node], min(c.least[2*node], c.least[2*node+1]))
}
