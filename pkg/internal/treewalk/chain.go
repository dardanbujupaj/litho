// Package treewalk walks the trees and chains of a document's object graph.
package treewalk

import (
	"context"
	"slices"
)

// Follow follows from node a chain whose every link leads to one other, a role
// map's names or the /D of a destination, and returns what step answers at its
// end, or loop when the chain comes back to a link it passed. step returns the
// next link, or its answer with done set.
//
// known keeps the answer of each link passed, which is every other's: chains
// that share their end are read once, where thousands of items each reading one
// of thousands of links anew would take the square. key names a link; keyed is
// false for one nothing else can name, a direct object, which the chain holds
// within itself and so cannot come back to. The answer of a chain ctx cut short
// is loop, and is not kept.
func Follow[N any, K comparable, V any](ctx context.Context, known map[K]V, node N, key func(N) (k K, keyed bool), step func(N) (next N, answer V, done bool), loop V) V {
	var path []K
	var onPath map[K]bool // Set once the path is long.
	answer := loop
	for {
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
		if ctx.Err() != nil {
			return loop
		}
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
