package document

import (
	"context"
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// MaxTreeDepth is the deepest level the recursive walks of a document's trees
// read, the structure tree and the outline. Anti-DoS guard, not spec-mandated:
// ISO 32000-1 sets no depth on them, each level costs Go stack frames, and a
// goroutine whose stack passes 250 MB on a 32-bit platform, 1 GB on a 64-bit
// one, ends the process. Such a walk ends on what it builds of the nodes below
// one, which a loop cannot give it; [Descend] serves the walks that do not,
// with no bound. A tree past the bound fails the call ([TreeTooDeep]): nothing
// below it is left out.
//
// # Corpus evidence
//
//   - probe, pdf: a structure tree and an outline nested to the bound are
//     read, pruned, split and merged on a goroutine stack of 64 MB or less.
const MaxTreeDepth = 1 << 14

// TreeTooDeep returns the error of a tree nested past [MaxTreeDepth]. tree
// names it, as "the outline".
func TreeTooDeep(tree string) error { return treeTooDeepError(tree) }

// treeTooDeepError is the error of [TreeTooDeep], the name of the tree.
type treeTooDeepError string

// Error says what nests too deep.
func (e treeTooDeepError) Error() string {
	return fmt.Sprintf("%v: %s nests deeper than %d levels", ErrMalformedPDF, string(e), MaxTreeDepth)
}

// Unwrap returns [ErrMalformedPDF].
func (e treeTooDeepError) Unwrap() error { return ErrMalformedPDF }

// IsTreeTooDeep reports whether err is one of [TreeTooDeep]. A caller that
// passes over what the file damages asks it first: the tree is sound, and
// leaving it out would lose it without a word.
func IsTreeTooDeep(err error) bool {
	var tooDeep treeTooDeepError
	return errors.As(err, &tooDeep)
}

// Descend walks a tree from the nodes of a list, each node before the ones
// under it, in the order the lists hold them. visit takes a node and what the
// node above passed down, in for the first ones, and returns the list of nodes
// under it and what to pass them. An error from visit, or the end of ctx, ends
// the walk and is returned.
//
// It is [treewalk.Walk] over such lists. visit keeps a node from being visited
// twice ([VisitedBefore]), which ends a cycle and holds the work to the size of
// the file.
func Descend[C any](ctx context.Context, nodes ast.PdfArray, in C, visit func(node ast.PdfObject, in C) (ast.PdfArray, C, error)) error {
	type list struct {
		nodes ast.PdfArray
		in    C
	}
	push := func(s *treewalk.Stack[list], l list) {
		if len(l.nodes) > 0 {
			s.Push(l)
		}
	}
	if len(nodes) == 0 {
		return nil
	}
	var failed error
	if treewalk.Walk(ctx, func(s *treewalk.Stack[list], l list) bool {
		below, down, err := visit(l.nodes[0], l.in)
		if err != nil {
			failed = err
			return false
		}
		push(s, list{below, down})
		push(s, list{l.nodes[1:], l.in})
		return true
	}, list{nodes, in}) {
		return nil
	}
	if failed != nil {
		return failed
	}
	return ctx.Err()
}
