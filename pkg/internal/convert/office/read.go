package office

import (
	"context"
	"io"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// DefaultMaxInputBytes is the source cap when Options.MaxInputBytes is
// zero.
const DefaultMaxInputBytes = limits.DefaultMaxConvertInputBytes

// ReadAll reads src to its end, at most maxBytes bytes
// ([DefaultMaxInputBytes] when maxBytes is zero or less), and fails with
// [limits.ErrInputTooLarge] past that. It returns ctx's error when ctx ends
// first.
func ReadAll(ctx context.Context, src io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxInputBytes
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(ctxReader{ctx: ctx, r: src}, maxBytes+1))
	if err != nil {
		return nil, readError(err)
	}
	if int64(len(data)) > maxBytes {
		return nil, limits.SourceTooLong(maxBytes)
	}
	return data, nil
}
