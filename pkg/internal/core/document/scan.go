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

// scanFile hands visit the size bytes of r in chunks, in order. Each chunk
// starts with the end of the one before from where an object header the
// boundary cuts may start ([openHeaderStart]), so every header is whole in the
// chunk that ends it, with the byte before it and the one after. What lies in
// both chunks is handed out twice.
//
// It checks ctx once per chunk. visit must not keep the bytes.
func scanFile(ctx context.Context, r io.ReaderAt, size int64, visit func(scanChunk)) error {
	buf := make([]byte, min(scanChunkSize, size))
	kept := 0
	for pos := int64(0); pos < size; {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("scanning the file at %d: %w", pos, err)
		}
		want := min(int64(len(buf)-kept), size-pos)
		n, err := r.ReadAt(buf[kept:int64(kept)+want], pos)
		if err != nil && err != io.EOF {
			return fmt.Errorf("scanning the file at %d: %w", pos, err)
		}
		c := scanChunk{data: buf[:kept+n], base: pos - int64(kept)}
		pos += int64(n)
		c.last = pos >= size || int64(n) < want
		visit(c)
		if c.last {
			return nil
		}
		// A run of digits or white space that fills half a chunk is no
		// header, and keeping it would leave no room to read on.
		from := openHeaderStart(c.data)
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
