package email

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

const (
	// windowBytes is how much of a source on disk the reader looks at in one
	// read. What a longer line takes past it is charged.
	windowBytes = 64 << 10
	// wholeLine keeps a line whole ([reading.line]), and lineStart enough of
	// one to tell a boundary, which has 70 bytes at most (RFC 2046, 5.1.1), or
	// the name of a field.
	wholeLine = math.MaxInt
	lineStart = 4 << 10
)

// span is a stretch of a source, or of a part decoded from one: the bytes stay
// where they are until they are read. The zero span is empty.
type span struct {
	// data holds the bytes of a source in memory, and is nil for one on disk,
	// whose n bytes at off in at are the span's.
	data   []byte
	at     io.ReaderAt
	off, n int64
}

// held returns the span of data.
func held(data []byte) span { return span{data: data, n: int64(len(data))} }

// spanKey tells the bytes of a span from those of another.
type spanKey struct {
	first  *byte
	at     io.ReaderAt
	off, n int64
}

// key returns the key of s.
func (s span) key() spanKey {
	k := spanKey{at: s.at, off: s.off, n: s.n}
	if len(s.data) > 0 {
		k.first = &s.data[0]
	}
	return k
}

// cut returns the bytes of s from start to end.
func (s span) cut(start, end int64) span {
	if s.data != nil {
		return held(s.data[start:end])
	}
	return span{at: s.at, off: s.off + start, n: end - start}
}

// from returns the bytes of s from start on.
func (s span) from(start int64) span { return s.cut(start, s.n) }

// reader returns a reader of the bytes, which fails once ctx ends.
func (s span) reader(ctx context.Context) io.Reader {
	if s.data != nil || s.n == 0 {
		return bytes.NewReader(s.data)
	}
	return ctxReader{ctx, io.NewSectionReader(s.at, s.off, s.n)}
}

// ctxReader reads r until ctx ends.
type ctxReader struct {
	ctx context.Context //nolint:containedctx // it lives as long as the read of one part
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// sourceSpan returns the bytes of src.
func sourceSpan(ctx context.Context, src *office.Source) (span, error) {
	if !src.InMemory() {
		return span{at: src, n: src.Size()}, nil
	}
	data, err := src.Bytes(ctx)
	return held(data), err
}

// window is the stretch of a source on disk a reading holds.
type window struct {
	at  io.ReaderAt
	off int64
	buf []byte
}

// peek returns bytes of s from off on: n at least, unless s ends before, and as
// many more as are at hand. They last until the next call. A source that does
// not read ends there, and the reading fails with its error.
func (r *reading) peek(s span, off int64, n int) []byte {
	if s.data != nil {
		return s.data[off:]
	}
	left := s.n - off
	if left <= 0 || r.failed != nil {
		return nil
	}
	n = int(min(int64(n), left)) // fits int: at most n
	w, at := &r.window, s.off+off
	if w.at != s.at || at < w.off || at+int64(n) > w.off+int64(len(w.buf)) {
		size := int(min(int64(max(n, windowBytes)), left)) // fits int: at most the larger of two ints
		if cap(w.buf) < size {
			if size > windowBytes && !r.hold(size-max(cap(w.buf), windowBytes), 1, "a line of the message") {
				w.at = nil
				return nil
			}
			w.buf = make([]byte, size)
		}
		w.at, w.off, w.buf = s.at, at, w.buf[:size]
		if m, err := s.at.ReadAt(w.buf, at); m < size {
			r.failed, w.at = fmt.Errorf("reading the message: %w", err), nil
			return nil
		}
	}
	b := w.buf[at-w.off:]
	return b[:min(int64(len(b)), left)]
}

// line returns the line of s that starts at off without its end, CR LF, LF or
// CR, and where the next one starts. Of a line longer than keep it returns as
// many bytes. The bytes last until the next call of a method of r.
func (r *reading) line(s span, off int64, keep int) (l []byte, next int64) {
	for n := 1; ; {
		b := r.peek(s, off, n)
		i := bytes.IndexAny(b, "\r\n")
		if i < 0 {
			switch {
			case r.failed != nil || off+int64(len(b)) >= s.n:
				return b[:min(len(b), keep)], s.n
			case len(b) > keep:
				l = bytes.Clone(b[:keep])
				for next = off + int64(len(b)); next < s.n && r.failed == nil; next += int64(len(b)) {
					b = r.peek(s, next, 1)
					if i := bytes.IndexAny(b, "\r\n"); i >= 0 {
						_, next = r.line(s, next+int64(i), keep)
						return l, next
					}
				}
				return l, s.n
			}
			n = 2 * len(b)
			continue
		}
		next = off + int64(i) + 1
		if b[i] == '\r' && next < s.n {
			if b = r.peek(s, off, i+2); i+1 < len(b) && b[i+1] == '\n' {
				next++
			}
		}
		return b[:min(i, keep, len(b))], next
	}
}

// find returns where pattern stands first in s from off on, -1 for nowhere.
func (r *reading) find(s span, off int64, pattern []byte) int64 {
	for {
		b := r.peek(s, off, len(pattern))
		if len(b) < len(pattern) {
			return -1
		}
		if i := bytes.Index(b, pattern); i >= 0 {
			return off + int64(i)
		}
		off += int64(len(b) - len(pattern) + 1)
	}
}

// open returns s decoded from enc as a span of its own, itself when it is not
// encoded. What decoding makes is held as the source is: in memory up to a
// share of the budget, in a temporary file past it.
func (r *reading) open(s span, enc transfer) (span, error) {
	if enc == identity {
		return s, nil
	}
	hold := r.Hold
	if hold > 0 {
		hold = max(hold-r.held, 1)
	}
	src, err := office.ReadSource(r.ctx, enc.reader(r.ctx, s), office.SourceOptions{MaxBytes: s.n + 1, Hold: hold, Dir: r.TempDir})
	if err != nil {
		return span{}, fmt.Errorf("decoding a part of the message: %w", err)
	}
	r.decoded = append(r.decoded, src)
	if src.InMemory() {
		r.held += src.Size()
	}
	return sourceSpan(r.ctx, src)
}

// bytes returns the bytes of s in one piece, and how many of them it charged
// to the budget: none for those held already.
func (r *reading) bytes(s span) ([]byte, int64, error) {
	if s.data != nil || s.n == 0 {
		return s.data, 0, nil
	}
	if err := r.mem.ChargeUnits(s.n, 1, "a part of the message"); err != nil {
		return nil, 0, err
	}
	b := make([]byte, s.n)
	if _, err := io.ReadFull(s.reader(r.ctx), b); err != nil {
		return nil, 0, fmt.Errorf("reading the message: %w", err)
	}
	return b, s.n, nil
}

// bodyText returns s decoded, text of a body, counted by [reading.takeText].
func (r *reading) bodyText(s span, enc transfer) ([]byte, error) {
	if enc == identity && s.data != nil {
		return s.data, r.takeText(len(s.data))
	}
	// One byte past the room is enough to know that the text is.
	room := r.MaxTextBytes - r.taken + 1
	size := min(enc.most(s.n), room)
	if err := r.mem.ChargeUnits(size, 1, "the text of the message"); err != nil {
		return nil, err
	}
	b, err := readAll(io.LimitReader(enc.reader(r.ctx, s), room), make([]byte, 0, size))
	if err != nil {
		return nil, fmt.Errorf("reading the message: %w", err)
	}
	r.mem.Release(size)
	return b, r.takeText(len(b))
}

// readAll reads r to its end into b, whose capacity holds it.
func readAll(r io.Reader, b []byte) ([]byte, error) {
	for {
		if len(b) == cap(b) {
			b = append(b, 0)[:len(b)]
		}
		n, err := r.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err == io.EOF {
			return b, nil
		}
		if err != nil {
			return b, err
		}
	}
}
