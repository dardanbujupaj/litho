package limits

import (
	"context"
	"sync/atomic"
)

// whole is the context of a reading [Whole] made.
type whole struct {
	context.Context

	// refused holds the first refusal, nil for none.
	refused atomic.Pointer[error]
}

// wholeKey addresses the innermost [whole] of a context.
type wholeKey struct{}

// Whole returns the context of a reading that must not lose what a limit
// refuses: a page drawn, its text extracted, its transparency flattened. Such a
// reading skips what the file damages, as a viewer does, at many places that do
// not tell damage from a limit. Under the context, the first refusal of a limit
// ([Field]) met anywhere the document is read ([Refused]) has the context's Err
// report it cancelled, so the reading stops, and end then sets the error of the
// reading to the refusal, unless it reports one already. The caller defers end
// with the address of its named error.
//
// A reading within another answers for itself: what it is refused does not end
// the outer one, which receives the error.
func Whole(ctx context.Context) (_ context.Context, end func(err *error)) {
	w := &whole{Context: ctx}
	return w, func(err *error) {
		if refused := w.refused.Load(); refused != nil && Field(*err) == "" {
			*err = *refused
		}
	}
}

// Err returns [context.Canceled] once a limit refused what the reading asked
// for, and otherwise what the context the reading was given returns. Done does
// not tell the refusal: nothing waits for what the reading itself does.
func (w *whole) Err() error {
	if w.refused.Load() != nil {
		return context.Canceled
	}
	return w.Context.Err()
}

func (w *whole) Value(key any) any {
	if key == (wholeKey{}) {
		return w
	}
	return w.Context.Value(key)
}

// Refused ends the reading of ctx when err is the refusal of a limit ([Whole]),
// and does nothing for any other error, nil included, or outside of one.
func Refused(ctx context.Context, err error) {
	if err == nil || Field(err) == "" {
		return
	}
	if w, ok := ctx.Value(wholeKey{}).(*whole); ok {
		refusal := err // err itself would escape to the heap at every call
		w.refused.CompareAndSwap(nil, &refusal)
	}
}
