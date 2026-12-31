package sheet

import (
	"cmp"
	"context"
	"slices"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// mergeIndex finds the merge that covers a cell in the time a few searches
// take, for a cost that follows the merges and not the cells they cover: a
// segment tree over the runs of rows no merge starts or ends in, whose nodes
// hold the columns merged across all their rows. Once made it does not change.
type mergeIndex struct {
	// all are the merges in the order the file lists them.
	all []Range
	// starts are the first rows of the runs, rising, the last one past the end
	// of every merge.
	starts []int
	// nodes are the tree: the run i at len(starts)-1+i, the parent of n at n/2.
	// The columns of one are disjoint and rise.
	nodes [][]mergeSpan
}

// mergeSpan is columns that belong to the merge at of [mergeIndex.all], but for
// the rows a later merge takes in another node.
type mergeSpan struct {
	first, last int
	at          int
}

// mergeCost is what one merge costs the conversion's budget: itself, by its
// place and by its first cell, the runs of rows it starts and ends with their
// nodes, and the columns it has in them. mergeSpanCost is one more run of
// columns, a merge of many rows reaching several nodes.
//
// The bytes of a merge in a file are fewer: a sheet of thousands of merges
// that cross one another is charged for what its index holds.
const (
	mergeCost     = 320
	mergeSpanCost = 48
)

// newMergeIndex returns the index of the merges of ms, of two cells at least
// and within the sheet, without those whose first cell an earlier one covers.
// It is charged to the budget ctx carries, and holds no merge once the budget
// refuses it or ctx ends, which both stop the conversion.
func newMergeIndex(ctx context.Context, ms []Range) mergeIndex {
	x := mergeIndex{}
	mem := limits.BudgetFrom(ctx)
	if len(ms) == 0 || !mem.Take(int64(len(ms)), mergeCost, "merged cells") {
		return x
	}
	x.starts = make([]int, 0, 2*len(ms))
	for _, m := range ms {
		x.starts = append(x.starts, m.FirstRow, m.LastRow+1)
	}
	slices.Sort(x.starts)
	x.starts = slices.Compact(x.starts)
	runs := len(x.starts) - 1
	x.nodes = make([][]mergeSpan, 2*runs)
	for i, m := range ms {
		if i%rowsPerCheck == 0 && ctx.Err() != nil {
			return mergeIndex{}
		}
		if _, ok := x.covering(m.FirstRow, m.FirstColumn); ok {
			continue
		}
		x.all = append(x.all, m)
		s := mergeSpan{first: m.FirstColumn, last: m.LastColumn, at: len(x.all) - 1}
		grown := 0
		lo, hi := sort.SearchInts(x.starts, m.FirstRow)+runs, sort.SearchInts(x.starts, m.LastRow+1)+runs
		for ; lo < hi; lo, hi = lo/2, hi/2 {
			if lo%2 == 1 {
				grown += x.put(lo, s)
				lo++
			}
			if hi%2 == 1 {
				hi--
				grown += x.put(hi, s)
			}
		}
		if grown > 1 && !mem.Take(int64(grown-1), mergeSpanCost, "merged cells") {
			return mergeIndex{}
		}
	}
	return x
}

// put gives the columns of s in a node to s, and returns how many runs of
// columns the node gained.
func (x *mergeIndex) put(node int, s mergeSpan) int {
	spans := x.nodes[node]
	i := sort.Search(len(spans), func(i int) bool { return spans[i].last >= s.first })
	j := i + sort.Search(len(spans)-i, func(j int) bool { return spans[i+j].first > s.last })
	in := make([]mergeSpan, 0, 3)
	if i < j && spans[i].first < s.first {
		in = append(in, mergeSpan{first: spans[i].first, last: s.first - 1, at: spans[i].at})
	}
	in = append(in, s)
	if i < j && spans[j-1].last > s.last {
		in = append(in, mergeSpan{first: s.last + 1, last: spans[j-1].last, at: spans[j-1].at})
	}
	x.nodes[node] = slices.Replace(spans, i, j, in...)
	return len(in) - (j - i)
}

// covering returns the first cell of the merge that covers the cell at the row
// r and the column c, the last listed of those that hold it, and false for a
// cell no merge covers, the first of one among them.
func (x *mergeIndex) covering(r, c int) ([2]int, bool) {
	runs := len(x.starts) - 1
	if runs < 1 || r < x.starts[0] || r >= x.starts[runs] {
		return [2]int{}, false
	}
	at := -1
	run, exact := slices.BinarySearch(x.starts, r)
	if !exact {
		run--
	}
	for n := run + runs; n > 0; n /= 2 {
		spans := x.nodes[n]
		if len(spans) == 0 {
			continue
		}
		i, _ := slices.BinarySearchFunc(spans, c, func(s mergeSpan, c int) int { return cmp.Compare(s.last, c) })
		if i < len(spans) && spans[i].first <= c {
			at = max(at, spans[i].at)
		}
	}
	if at < 0 {
		return [2]int{}, false
	}
	first := [2]int{x.all[at].FirstRow, x.all[at].FirstColumn}
	return first, first != [2]int{r, c}
}
