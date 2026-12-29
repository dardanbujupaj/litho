package writer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// Spool keeps the raw bytes of streams in a temp file instead of memory. A
// writer that makes more stream data than it wants to hold until the file
// is serialized moves each stream into the spool and queues the stream
// [Spool.Stream] returns in its place: the serializer reads the bytes back
// from the file, so the output is the same, byte for byte, as with the
// stream held in memory.
//
// The file is created on the first call that writes to it, in the
// spool's directory, and [Spool.Close] closes and removes it. A Spool
// is safe for concurrent use; the streams and blobs it returns may be read
// from any goroutine, until Close.
type Spool struct {
	dir  string
	mu   sync.Mutex
	f    *os.File
	size int64
}

// NewSpool returns a spool whose file goes in dir, the operating system's
// temporary directory when dir is empty. It creates nothing yet.
func NewSpool(dir string) *Spool {
	return &Spool{dir: dir}
}

// Stream writes data to the spool's file and returns a stream with dict
// whose bytes read data back from the file. data is not kept: the caller
// may drop it. The returned stream reads the file on every call to its
// Bytes, and keeps nothing, and its Reader reads the file in pieces, so
// the serializer copies the bytes to the output without holding them
// whole. It fails when the file cannot be created or written.
func (s *Spool) Stream(dict ast.PdfDict, data []byte) (ast.PdfStream, error) {
	b, err := s.Put(data)
	if err != nil {
		return ast.PdfStream{}, err
	}
	return b.Stream(dict), nil
}

// Put writes data to the spool's file and returns the blob that reads it
// back. data is not kept: the caller may drop it. It fails when the file
// cannot be created or written.
func (s *Spool) Put(data []byte) (Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.file()
	if err != nil {
		return Blob{}, err
	}
	off := s.size
	if _, err := f.WriteAt(data, off); err != nil {
		return Blob{}, fmt.Errorf("writing the spool file: %w", err)
	}
	s.size += int64(len(data))
	return Blob{f: f, off: off, n: int64(len(data))}, nil
}

// Write appends what write writes to the spool's file and returns the blob
// that reads it back, and write's error when it fails: the file then keeps
// nothing of it. Another call waits for it, so write must not call a method
// of the spool.
func (s *Spool) Write(write func(io.Writer) error) (Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.file()
	if err != nil {
		return Blob{}, err
	}
	out := io.NewOffsetWriter(f, s.size)
	// A compressor writes some hundred bytes at a time.
	buffered := bufio.NewWriterSize(out, 64<<10)
	if err := write(buffered); err != nil {
		return Blob{}, err
	}
	if err := buffered.Flush(); err != nil {
		return Blob{}, fmt.Errorf("writing the spool file: %w", err)
	}
	n, err := out.Seek(0, io.SeekCurrent)
	if err != nil {
		return Blob{}, fmt.Errorf("writing the spool file: %w", err)
	}
	b := Blob{f: f, off: s.size, n: n}
	s.size += n
	return b, nil
}

// file returns the spool's file, made on the first call. The caller holds the
// lock.
func (s *Spool) file() (*os.File, error) {
	if s.f == nil {
		f, err := os.CreateTemp(s.dir, "litho-spool-*")
		if err != nil {
			return nil, fmt.Errorf("creating the spool file: %w", err)
		}
		s.f = f
	}
	return s.f, nil
}

// Rewrite writes data in place of what old, a stream [Spool.Stream]
// returned, holds, and returns the stream with old's dictionary that reads
// it back: old must not be read during or after the call. It takes old's
// room in the file when data fits it, so a file of rewritten streams does not
// grow.
func (s *Spool) Rewrite(old ast.PdfStream, data []byte) (ast.PdfStream, error) {
	r, _ := old.Reader()
	if sec, ok := r.(*io.SectionReader); ok && int64(len(data)) <= sec.Size() {
		s.mu.Lock()
		if at, off, _ := sec.Outer(); s.f != nil && at == io.ReaderAt(s.f) {
			defer s.mu.Unlock()
			if _, err := s.f.WriteAt(data, off); err != nil {
				return ast.PdfStream{}, fmt.Errorf("writing the spool file: %w", err)
			}
			b := Blob{f: s.f, off: off, n: int64(len(data))}
			return b.Stream(old.Dict), nil
		}
		// Stream takes the lock itself.
		s.mu.Unlock()
	}
	return s.Stream(old.Dict, data)
}

// Blob is bytes a [Spool] holds in its file. It keeps no byte in memory:
// every read goes to the file, and a read of a blob that holds bytes fails
// once the spool is closed. The zero Blob is empty.
type Blob struct {
	f      *os.File
	off, n int64
}

// Stream returns the stream of dict and the blob's bytes, as [Spool.Stream]
// returns one.
func (b Blob) Stream(dict ast.PdfDict) ast.PdfStream {
	return ast.NewLazyStreamReader(dict, b.n, b.Bytes, b.Reader)
}

// Len returns the bytes of the blob.
func (b Blob) Len() int64 { return b.n }

// Reader returns a reader over the blob's bytes, read from the file as the
// caller reads.
func (b Blob) Reader() io.Reader {
	if b.f == nil {
		return eofReader{}
	}
	return io.NewSectionReader(b.f, b.off, b.n)
}

// Bytes reads the blob's bytes into a new slice.
func (b Blob) Bytes(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Write bounds no blob, so one can pass int on a 32-bit platform.
	size := intconv.Clamp(b.n)
	if int64(size) != b.n {
		return nil, fmt.Errorf("reading the spool file: a blob of %d bytes does not fit in memory", b.n)
	}
	buf := make([]byte, size)
	if b.n == 0 {
		return buf, nil
	}
	if _, err := b.f.ReadAt(buf, b.off); err != nil {
		return nil, fmt.Errorf("reading the spool file: %w", err)
	}
	return buf, nil
}

// eofReader is the reader of the zero Blob.
type eofReader struct{}

func (eofReader) Read([]byte) (int, error) { return 0, io.EOF }

// Size returns the bytes the spool's file holds.
func (s *Spool) Size() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.size
}

// Close closes and removes the spool's file, if it made one. The streams
// and blobs it returned that hold bytes fail to read after it, and
// [Spool.Size] keeps its value. Calling Close again does nothing. Don't write
// to the spool after Close: the write makes a new file, which only another
// Close removes.
func (s *Spool) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	name := s.f.Name()
	closeErr := s.f.Close()
	s.f = nil
	return errors.Join(closeErr, os.Remove(name))
}
