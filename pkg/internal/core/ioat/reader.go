package ioat

import (
	"bytes"
	"io"
)

// Reader is a stateful, buffered reader built on an [io.ReaderAt], or on a
// byte slice ([NewBytesReader]). It is NOT safe for concurrent use. Each
// goroutine must create its own Reader from the same [io.ReaderAt], which is
// position-independent and concurrent-safe.
type Reader struct {
	r    io.ReaderAt
	size int64

	// limit is where the data ends for reads: size, unless [Reader.SetLimit]
	// moved it closer.
	limit int64

	offset int64
	buf    []byte
	bufPos int
	bufLen int

	// data holds the whole input when [NewBytesReader] made the Reader, and
	// a fill then slices it instead of copying into a buffer of its own.
	data     []byte
	inMemory bool

	// want is the size of the next fill with no limit set: it starts at
	// [minBufSize] and doubles up to [maxBufSize] each time a fill reads at
	// least that much. An int32 packs with inMemory, which keeps a Reader in
	// a smaller allocation class: each object read from a file makes one.
	want int32
}

// minBufSize is the first fill of a [Reader] with no limit set. Most readers
// parse one object and read a few hundred bytes, and a buffer the size of a
// long sequential read would be allocated and cleared for each of them.
const minBufSize = 512

// maxBufSize balances syscall overhead and per-Reader memory at 32 KB. A
// Reader reaches it after a few fills of a long sequential read.
const maxBufSize = 32768

// NewReader returns a buffered [Reader] over the first size bytes of r,
// positioned at offset.
//
// The buffer grows with the reads: the first fill reads 512 bytes at most,
// and each fill that reads its whole size doubles the next, up to 32 KB. A
// fill under a limit ([Reader.SetLimit]) reads up to the limit, 32 KB at
// most.
//
// The data ends at size. offset is not checked: at a negative one, r answers
// the read, and its error comes back as is.
func NewReader(r io.ReaderAt, size int64, offset int64) *Reader {
	return &Reader{
		r:      r,
		size:   size,
		limit:  size,
		offset: offset,
		want:   minBufSize,
	}
}

// NewBytesReader returns a [Reader] over data, positioned at offset. It reads
// data in place: it allocates no buffer and copies nothing, so data must not
// change while the Reader, or a stream parsed through it, reads it. It yields
// the bytes [NewReader] over a [bytes.Reader] of data yields, though one
// [Reader.Read] can return more of them. A read at a negative offset returns
// [ErrNegativeOffset].
func NewBytesReader(data []byte, offset int64) *Reader {
	return &Reader{
		size:     int64(len(data)),
		limit:    int64(len(data)),
		offset:   offset,
		data:     data,
		inMemory: true,
	}
}

// SetLimit ends the data at limit: a read at or past it returns [io.EOF], as
// though the underlying reader stopped there. A limit below zero or past the
// size of the data restores that size, as [Reader.ClearLimit] does. The
// position stays. Where bytes past limit are buffered, the buffer is dropped,
// and [Reader.UnreadByte] returns [ErrUnreadByte] until a read returns a byte.
func (b *Reader) SetLimit(limit int64) {
	if limit < 0 || limit > b.size {
		limit = b.size
	}
	if b.offset > limit {
		b.offset = b.Position()
		b.bufPos = 0
		b.bufLen = 0
	}
	b.limit = limit
}

// ClearLimit lifts a limit [Reader.SetLimit] set, so reads run on to the size
// of the data. The position and the buffer stay.
func (b *Reader) ClearLimit() {
	b.limit = b.size
}

// fill replaces the consumed buffer with the bytes that follow, never past the
// limit. It returns [io.EOF] there, or where the underlying reader yields no
// byte and no error. It returns that reader's error as is.
func (b *Reader) fill() error {
	if b.offset >= b.limit {
		return io.EOF
	}

	if b.inMemory {
		if b.offset < 0 {
			return ErrNegativeOffset
		}
		b.buf = b.data[b.offset:b.limit]
		b.bufPos = 0
		b.bufLen = len(b.buf)
		b.offset = b.limit
		return nil
	}

	size := int(b.want)
	if b.limit < b.size {
		// A limit says where the data ends, so reading up to it at once
		// costs no more memory than the read needs.
		size = maxBufSize
	}
	// remaining is negative only when the difference overflows, from an offset
	// far below zero: the underlying reader then refuses the offset.
	if remaining := b.limit - b.offset; remaining >= 0 && remaining < int64(size) {
		size = int(remaining) // fits int: below size, at most maxBufSize
	}
	if cap(b.buf) < size {
		b.buf = make([]byte, size)
	}
	buf := b.buf[:size]
	n, err := b.r.ReadAt(buf, b.offset)
	b.bufPos = 0
	b.bufLen = n
	b.offset += int64(n)
	if n >= int(b.want) && b.want < maxBufSize {
		b.want = min(2*b.want, maxBufSize)
	}

	// An error that comes with bytes waits: the next fill starts past them and
	// meets it again if it holds.
	if n > 0 {
		return nil
	}
	if err != nil {
		return err
	}
	return io.EOF
}

// ReadByte implements [io.ByteReader]. At the limit it returns [io.EOF], and
// an error of the underlying reader comes back as is.
//
// The lexer reads every byte of an object or a content stream here, so it is
// shaped to be inlined: it is at the compiler's budget, and
// -gcflags=-m=2 tells whether a change still fits.
func (b *Reader) ReadByte() (c byte, err error) {
	if b.bufPos < b.bufLen || b.fillByte(&err) {
		c = b.buf[b.bufPos]
		b.bufPos++
	}
	return
}

// fillByte fills the consumed buffer for [Reader.ReadByte] and reports whether
// it holds a byte, leaving the error of the fill in err otherwise. Inlined, it
// would put ReadByte past the budget.
//
//go:noinline
func (b *Reader) fillByte(err *error) bool {
	*err = b.fill()
	return *err == nil
}

// UnreadByte makes the next read return the last byte again. It is safe once
// after a read that returned a byte. It returns [ErrUnreadByte] when the buffer
// holds no byte to step back over, as before the first read and after a
// [Reader.Seek].
func (b *Reader) UnreadByte() error {
	if b.bufPos <= 0 {
		return ErrUnreadByte
	}
	b.bufPos--
	return nil
}

// Read implements [io.Reader]. It copies from one fill of the buffer, so n can
// be less than len(p) before the data ends. At the limit it returns 0 and
// [io.EOF], and an error of the underlying reader comes back as is. An empty p
// returns 0 and nil, even at the limit.
func (b *Reader) Read(p []byte) (n int, err error) {
	if len(p) == 0 {
		return 0, nil
	}

	if b.bufPos >= b.bufLen {
		err := b.fill()
		if err != nil {
			return 0, err
		}
	}

	n = copy(p, b.buf[b.bufPos:b.bufLen])
	b.bufPos += n
	return n, nil
}

// Buffered returns the bytes that follow the position, at least one and as many
// as the buffer holds, filling it when none is left, and moves nothing:
// [Reader.Discard] steps past the ones the caller has read. At the limit it
// returns [io.EOF], and an error of the underlying reader comes back as is. The
// slice is the Reader's own: it stays unchanged until the next call that reads,
// and the caller must not write to it.
func (b *Reader) Buffered() ([]byte, error) {
	if b.bufPos >= b.bufLen {
		if err := b.fill(); err != nil {
			return nil, err
		}
	}
	return b.buf[b.bufPos:b.bufLen], nil
}

// Discard moves the position past the next n bytes, at most as many as the last
// [Reader.Buffered] returned: it stops at the end of the buffer for a larger n.
func (b *Reader) Discard(n int) {
	b.bufPos += min(n, b.bufLen-b.bufPos)
}

// Position returns the current absolute read position in the underlying
// ReaderAt, accounting for buffered but unconsumed bytes.
func (b *Reader) Position() int64 {
	return b.offset - int64(b.bufLen-b.bufPos)
}

// ReaderAt returns the underlying [io.ReaderAt]: for a Reader
// [NewBytesReader] made, a [bytes.Reader] of its data.
func (b *Reader) ReaderAt() io.ReaderAt {
	if b.inMemory {
		return bytes.NewReader(b.data)
	}
	return b.r
}

// Seek implements [io.Seeker], with [io.SeekEnd] counted from the limit. A
// position past the limit is accepted, and a read there returns [io.EOF].
//
// It returns [ErrSeekInvalidWhence] for an unknown whence, and
// [ErrSeekNegativePosition] for a negative position, a sum past the int64
// range included. The position then stays. A successful Seek drops
// the buffer, so [Reader.UnreadByte] returns [ErrUnreadByte] until a read
// returns a byte.
func (b *Reader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = b.offset - int64(b.bufLen-b.bufPos) + offset
	case io.SeekEnd:
		abs = b.limit + offset
	default:
		return 0, ErrSeekInvalidWhence
	}

	if abs < 0 {
		return 0, ErrSeekNegativePosition
	}

	b.offset = abs
	b.bufPos = 0
	b.bufLen = 0

	return abs, nil
}
