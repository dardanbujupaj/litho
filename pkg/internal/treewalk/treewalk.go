// Package treewalk walks the trees and chains of a document's object graph on
// a slice instead of the goroutine stack, so a tree as deep as the file can
// hold costs memory in proportion to it and never ends the process. The caller
// keeps the visited set that stops a cycle (document.VisitedBefore).
package treewalk

import (
	"context"
	"slices"
	"strconv"
)

// Stack holds the items a walk has still to visit. A visit adds to it with
// [Stack.Push].
type Stack[T any] struct {
	items []T
}

// Push adds items below the one being visited, to be visited in the order
// given: the first with all it adds itself, then the second, and all of them
// before the items the walk already held. An item that carries work to do once
// a subtree is done is pushed after that subtree.
func (s *Stack[T]) Push(items ...T) {
	s.items = append(s.items, items...)
}

// Walk visits roots in order, depth first, with the items each visit pushes.
// It ends early, returning false, when visit returns false or ctx ends.
func Walk[T any](ctx context.Context, visit func(s *Stack[T], item T) bool, roots ...T) bool {
	s := &Stack[T]{items: slices.Clone(roots)}
	slices.Reverse(s.items)
	for len(s.items) > 0 {
		if ctx.Err() != nil {
			return false
		}
		last := len(s.items) - 1
		item := s.items[last]
		clear(s.items[last:]) // The slot holds no reference past the visit.
		s.items = s.items[:last]
		if !visit(s, item) {
			return false
		}
		slices.Reverse(s.items[last:])
	}
	return true
}

// pathEnds is how many steps [Path.String] spells out from each end of a path
// longer than twice that many. It bounds what a message costs, not what a walk
// reaches: spelled whole, the paths of a chain of n nodes hold n*n/2 steps.
const pathEnds = 128

// Path is the way a walk took from its root to a node, spelled out only when a
// message needs it. The nil Path is the empty one.
type Path struct {
	parent *Path
	// head is the ancestor pathEnds steps from the root, once there is one.
	head      *Path
	depth     int
	index     int
	sep, name string
}

// Root returns the path of a walk's root, which reads as name.
func Root(name string) *Path {
	return (*Path)(nil).step(-1, "", name)
}

// Index returns the path of the entry i of the array at p, "p[i]".
func (p *Path) Index(i int) *Path {
	return p.step(i, "", "")
}

// Key returns the path of what name leads to from p, "p", sep and name.
func (p *Path) Key(sep, name string) *Path {
	return p.step(-1, sep, name)
}

// IndexKey is [Path.Index] followed by [Path.Key], as one step. A negative i
// stands for no array.
func (p *Path) IndexKey(i int, sep, name string) *Path {
	return p.step(i, sep, name)
}

func (p *Path) step(i int, sep, name string) *Path {
	next := &Path{parent: p, index: i, sep: sep, name: name, depth: 1}
	if p != nil {
		next.depth, next.head = p.depth+1, p.head
	}
	if next.depth == pathEnds {
		next.head = next
	}
	return next
}

// String spells the path out. One of more than twice pathEnds steps keeps that
// many at each end, around an ellipsis.
func (p *Path) String() string {
	if p == nil {
		return ""
	}
	if p.depth <= 2*pathEnds {
		return string(p.append(nil, p.depth))
	}
	b := p.head.append(nil, pathEnds)
	b = append(b, "..."...)
	return string(p.append(b, pathEnds))
}

// append appends the last n steps of p to b.
func (p *Path) append(b []byte, n int) []byte {
	steps := make([]*Path, 0, n)
	for ; p != nil && len(steps) < n; p = p.parent {
		steps = append(steps, p)
	}
	for _, s := range slices.Backward(steps) {
		if s.index >= 0 {
			b = append(b, '[')
			b = strconv.AppendInt(b, int64(s.index), 10)
			b = append(b, ']')
		}
		b = append(b, s.sep...)
		b = append(b, s.name...)
	}
	return b
}
