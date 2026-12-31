package compliance

import (
	"context"
	"fmt"
)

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
