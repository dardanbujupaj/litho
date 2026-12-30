package office

import (
	"archive/zip"
	"context"
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// EntryReader reads one package entry as it inflates. It fails with
// [ErrMalformed] for an entry that does not inflate, one byte past
// [EntryRoom] whatever the entry's header declares, and with its context's
// error once that ends. It is used by one goroutine.
type EntryReader struct {
	ctx  context.Context //nolint:containedctx // lives for one reading of the entry
	rc   io.ReadCloser
	mem  *limits.Budget
	name string
	room int64
	n    int64
}

// OpenEntry opens the package entry f, which errors call name, for reading
// under ctx and its memory budget. It refuses at once an entry whose header
// declares more than [EntryRoom]. The caller closes the reader.
func OpenEntry(ctx context.Context, f *zip.File, name string) (*EntryReader, error) {
	mem := limits.BudgetFrom(ctx)
	if f.UncompressedSize64 > uint64(max(EntryRoom(mem), 0)) {
		return nil, EntryTooLarge(mem, name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: opening the package entry %s: %w", ErrMalformed, warn.Shown(name), err)
	}
	return newEntryReader(ctx, rc, name), nil
}

// newEntryReader returns the reader of rc, the inflated bytes of the entry
// name.
func newEntryReader(ctx context.Context, rc io.ReadCloser, name string) *EntryReader {
	mem := limits.BudgetFrom(ctx)
	return &EntryReader{ctx: ctx, rc: rc, mem: mem, name: name, room: EntryRoom(mem)}
}

// Read reads the entry's next bytes into b.
func (r *EntryReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.n > r.room {
		return 0, EntryTooLarge(r.mem, r.name)
	}
	if left := r.room + 1 - r.n; int64(len(b)) > left {
		b = b[:left]
	}
	n, err := r.rc.Read(b)
	r.n += int64(n)
	if r.n > r.room {
		return n, EntryTooLarge(r.mem, r.name)
	}
	// io.EOF alone ends the entry: a failed read may wrap it.
	if err != nil && err != io.EOF {
		return n, fmt.Errorf("%w: reading the package entry %s: %w", ErrMalformed, warn.Shown(r.name), err)
	}
	return n, err
}

// Inflated returns how many bytes the reader has inflated.
func (r *EntryReader) Inflated() int64 { return r.n }

// Close closes the entry.
func (r *EntryReader) Close() error { return r.rc.Close() }
