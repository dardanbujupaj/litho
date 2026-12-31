package content

import (
	"bytes"
	"context"
	"fmt"
)

// Repeats reads the content streams of a walk that has to see every operator
// any reader sees in them, and keeps the operations of the ones it meets again:
// a stream several pages share, or a form drawn at several sizes.
//
// It keeps a stream from its second reading on, so one read once takes no
// memory, and nothing more once full: what it lacks is read again, which costs
// time, never a wrong answer. K names a stream. It is not safe for concurrent
// use.
type Repeats[K comparable] struct {
	// left is how many more bytes of operations ([RetainedBytes]) it may hold.
	left int64
	read map[repeatedKey[K]]*repeated
}

// repeatedKey is a stream and how it is read.
type repeatedKey[K comparable] struct {
	stream K
	glued  bool
}

// repeated is a stream read twice, nil for one read once: its operations, and
// whether it reads.
type repeated struct {
	ops []Operation
	ok  bool
}

// NewRepeats returns a Repeats that holds up to limit bytes.
func NewRepeats[K comparable](limit int64) *Repeats[K] {
	return &Repeats[K]{left: limit, read: make(map[repeatedKey[K]]*repeated)}
}

// Read calls visit with the operations of stream as written, then as read under
// [SplitGluedOperators]: a reader takes one of the two. decode returns the
// decoded stream, and whether it decodes whole. Read stops and returns false
// for a stream that does not decode or that the parser gives up on, which shows
// what a reader makes of it. It returns the errors of decode, visit and ctx.
// visit only reads the operations.
func (r *Repeats[K]) Read(ctx context.Context, stream K, decode func() ([]byte, bool, error), visit func(ops []Operation) error) (bool, error) {
	ctx = WithWholeStreams(ctx)
	var data []byte
	decoded := false
	for _, glued := range []bool{false, true} {
		key := repeatedKey[K]{stream, glued}
		found, again := r.read[key]
		if found == nil {
			if !decoded {
				var ok bool
				var err error
				if data, ok, err = decode(); err != nil || !ok {
					return false, err
				}
				decoded = true
			}
			var opts []Option
			if glued {
				opts = []Option{SplitGluedOperators()}
			}
			ops, err := ParseStreamData(ctx, data, opts...)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return false, fmt.Errorf("reading a content stream: %w", ctxErr)
			}
			found = &repeated{ops: ops, ok: err == nil && (len(ops) > 0 || len(bytes.TrimSpace(data)) == 0)}
			r.keep(key, found, again)
		}
		if !found.ok {
			return false, nil
		}
		if err := visit(found.ops); err != nil {
			return false, err
		}
	}
	return true, nil
}

// keep records that key was read, and holds what it gave when it was read
// before.
func (r *Repeats[K]) keep(key repeatedKey[K], found *repeated, again bool) {
	if !again {
		r.read[key] = nil
		return
	}
	if size := RetainedBytes(found.ops); size <= r.left {
		r.left -= size
		r.read[key] = found
	}
}
