package compliance

import (
	"context"
	"fmt"
	"slices"
)

// followChain follows from node a chain whose every link leads to one other,
// a role map's names or the /P of a structure element, and returns what step
// answers at its end, or loop when the chain comes back to a link it passed.
// step returns the next link, or its answer with done set.
//
// known keeps the answer of each link passed, which is every other's: chains
// that share their end are read once, where thousands of elements each reading
// one of thousands of links anew would take the square. key names a link;
// keyed is false for one nothing else can name, a direct object, which the
// chain holds within itself and so cannot come back to. The answer of a chain
// ctx cut short is loop, and is not kept.
func followChain[N any, K comparable, V any](ctx context.Context, known map[K]V, node N, key func(N) (k K, keyed bool), step func(N) (next N, answer V, done bool), loop V) V {
	var path []K
	var onPath map[K]bool // Set once the path is long.
	answer := loop
	for {
		if ctx.Err() != nil {
			return loop
		}
		if k, keyed := key(node); keyed {
			if v, ok := known[k]; ok {
				answer = v
				break
			}
			if onPath[k] || onPath == nil && slices.Contains(path, k) {
				break
			}
			path = append(path, k)
			switch {
			case onPath != nil:
				onPath[k] = true
			case len(path) == 16:
				onPath = make(map[K]bool, 2*len(path))
				for _, p := range path {
					onPath[p] = true
				}
			}
		}
		next, v, done := step(node)
		if done {
			answer = v
			break
		}
		node = next
	}
	for _, k := range path {
		known[k] = answer
	}
	return answer
}

// freeSteps is how far a lookup whose answer no other can share reaches before
// it draws on the [deepSteps] of its check: a namespace role map chain of more
// links, or Div, Part and NonStruct elements nested deeper. Real documents
// need one or two.
const freeSteps = 32

// maxDeepSteps bounds the steps one check spends past [freeSteps], over the
// whole document. Anti-DoS guard, not spec-mandated: such a lookup is made
// once for each element, so a chain of n of them costs n*n/2 steps. It leaves
// a document of a few hundred levels whole, and a check that reaches it judges
// nothing on the lookup it cut short and notes it ([noteUnchecked]).
const maxDeepSteps = 1 << 18

// deepSteps counts the steps a check has spent past [freeSteps]. The zero
// value has spent none. It belongs to one goroutine.
type deepSteps struct {
	spent int
	noted bool
}

// allow reports whether a lookup may take its step n, counted from 0, and
// otherwise notes that what was not checked.
func (d *deepSteps) allow(ctx context.Context, n int, what string) bool {
	if n < freeSteps {
		return true
	}
	if d.spent < maxDeepSteps {
		d.spent++
		return true
	}
	if !d.noted {
		d.noted = true
		noteUnchecked(ctx, fmt.Sprintf("%s more than %d levels deep not checked past %d steps", what, freeSteps, maxDeepSteps))
	}
	return false
}
