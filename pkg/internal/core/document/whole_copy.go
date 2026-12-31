package document

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/internal/crypto"
)

// wholeCopy is the context of a copy [WholeCopy] made.
type wholeCopy struct {
	context.Context

	// lost holds the error of the first stream met that cannot be decrypted,
	// nil for none.
	lost atomic.Pointer[error]
}

// wholeCopyKey addresses the innermost [wholeCopy] of a context.
type wholeCopyKey struct{}

// WholeCopy returns the context of an operation that hands a document's content
// on, a copy of it or its embedded files, and must not lose any of it to a stream
// that cannot be decrypted. The reading of a document goes on without such a
// stream at many places, as a viewer does: a page is drawn without that part of
// its content, and an object stream takes any number of objects with it, a page
// or the page tree among them.
//
// Under the context, the first read of such a stream's data, for an object it
// holds or for the data itself, has the context's Err report it cancelled, so the
// operation stops, and end then sets the operation's error to one that names the
// stream, unless it is that already. The caller defers end with the address of
// its named error. A stream the operation does not read does not count.
//
// [limits.Whole] does the same for what a limit refuses. A reading takes that
// one alone: it gives what the rest of the document holds.
func WholeCopy(ctx context.Context) (_ context.Context, end func(err *error)) {
	c := &wholeCopy{Context: ctx}
	return c, func(err *error) {
		if lost := c.lost.Load(); lost != nil && !errors.Is(*err, crypto.ErrUndecryptable) {
			*err = *lost
		}
	}
}

// Err returns [context.Canceled] once the copy lost a stream, and otherwise what
// the context it was given returns. Done does not tell it: nothing waits for
// what the copy itself does.
func (c *wholeCopy) Err() error {
	if c.lost.Load() != nil {
		return context.Canceled
	}
	return c.Context.Err()
}

func (c *wholeCopy) Value(key any) any {
	if key == (wholeCopyKey{}) {
		return c
	}
	return c.Context.Value(key)
}

// lostToCopy ends the copy of ctx when err comes from a stream that
// cannot be decrypted ([WholeCopy]), and does nothing for any other error, nil
// included, or outside of a copy.
func lostToCopy(ctx context.Context, err error) {
	if err == nil || !errors.Is(err, crypto.ErrUndecryptable) {
		return
	}
	if c, ok := ctx.Value(wholeCopyKey{}).(*wholeCopy); ok {
		lost := err // err itself would escape to the heap at every call
		c.lost.CompareAndSwap(nil, &lost)
	}
}
