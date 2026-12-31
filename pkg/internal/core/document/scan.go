package document

import (
	"bytes"
	"context"
	"fmt"
	"io"
)

// scanChunkSize is how many bytes a whole-file scan holds at once.
const scanChunkSize = 256 * 1024

// scanChunk is a run of the file's bytes that [scanFile] hands out.
type scanChunk struct {
	data []byte
	// base is the offset of data in the file.
	base int64
	// last reports that the file ends with data.
	last bool
}

// inner reports whether data[end:] still decides what ends at end: a keyword
// that ends the bytes of a chunk may go on in the next one, which holds it
// again.
func (c scanChunk) inner(end int) bool {
	return c.last || end < len(c.data)
}

// scanDone is what the visit of [scanFile] returns to end the scan.
const scanDone = -1

// scanFile is [scanRange] over the size bytes of r.
func scanFile(ctx context.Context, r io.ReaderAt, size int64, visit func(scanChunk) int) error {
	return scanRange(ctx, r, make([]byte, min(scanChunkSize, size)), 0, size, visit)
}

// scanRange hands visit the bytes of r from pos to end in chunks of at most
// len(buf) bytes, in order. visit returns where in the chunk the bytes start
// that the end of the chunk may cut, such as [openHeaderStart]: the next chunk
// starts with them, so what they hold is whole in one chunk. [scanDone] ends the
// scan.
//
// It checks ctx once per chunk. visit must not keep the bytes.
func scanRange(ctx context.Context, r io.ReaderAt, buf []byte, pos, end int64, visit func(scanChunk) int) error {
	kept := 0
	for pos < end {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("scanning the file at %d: %w", pos, err)
		}
		want := min(int64(len(buf)-kept), end-pos)
		n, err := r.ReadAt(buf[kept:int64(kept)+want], pos)
		if err != nil && err != io.EOF {
			return fmt.Errorf("scanning the file at %d: %w", pos, err)
		}
		c := scanChunk{data: buf[:kept+n], base: pos - int64(kept)}
		pos += int64(n)
		c.last = pos >= end || int64(n) < want
		from := visit(c)
		if c.last || from == scanDone {
			return nil
		}
		// Digits or white space that fill half a chunk are part of no
		// header, and keeping them would leave no room to read on.
		if len(c.data)-from > len(buf)/2 {
			from = len(c.data)
		}
		kept = copy(buf, c.data[from:])
	}
	return nil
}

// openHeaderStart returns where the bytes start that b[len(b):] may complete to
// an object header such as "12 0 obj", less the byte before them, which tells
// a header at the start of a line. They cover a cut "trailer" and "%%EOF" too.
// A header is then whole in the chunk that ends it, with the byte before it and
// the one after.
func openHeaderStart(b []byte) int {
	at := len(b)
	for _, part := range []string{"obj", "ob", "o"} {
		if bytes.HasSuffix(b, []byte(part)) {
			at -= len(part)
			break
		}
	}
	at = digitRunStart(b, spaceRunStart(b, at))
	at = digitRunStart(b, spaceRunStart(b, at))
	return max(0, min(at-1, len(b)-len("trailer")))
}
