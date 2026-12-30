package typeset

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// File is a file the document carries, written as an embedded file a reader
// lists beside the pages (ISO 32000-1, 7.11.4).
type File struct {
	// Name is the file's name, not empty and unlike every other file's of
	// the document.
	Name string
	// Desc says what the file is to a reader that lists the files, "" for
	// nothing. It is written from PDF 1.6 up (ISO 32000-1, Table 44), and
	// PDF/UA-2 asks for it (ISO 14289-2, 8.14.1).
	Desc string
	// MIMEType is the type of its content, "" for unknown.
	MIMEType string
	// Size is the number of its bytes.
	Size int64
	// Open returns a reader of the file's bytes. It is called as the document is
	// written, once for most files: see [docWriter.writeFile]. Every call
	// returns a reader of the same bytes, which nothing closes.
	Open func(ctx context.Context) (io.Reader, error)
}

// checkFiles reports files a document can't carry: one without a name or
// content, or two of one name, whose keys the name tree could not tell apart
// (ISO 32000-1, 7.9.6).
func checkFiles(files []File) error {
	seen := make(map[string]bool, len(files))
	for i, f := range files {
		if f.Name == "" || f.Open == nil || f.Size < 0 || seen[f.Name] {
			return fmt.Errorf("%w %d: no name of its own or no content", ErrInvalidFile, i+1)
		}
		seen[f.Name] = true
	}
	return nil
}

// writeFiles writes files as embedded files and returns the EmbeddedFiles
// name tree that lists them (ISO 32000-1, 7.11.4 and Table 31), one at a
// time.
//
// It writes no AFRelationship and lists no associated file: PDF 2.0 and
// PDF/A-3 define them (ISO 32000-2, 14.13; ISO 19005-3, 6.8), and the
// remediation to PDF/A-3 adds them.
func (w *docWriter) writeFiles(ctx context.Context, files []File) (ast.PdfDict, error) {
	names := make(ast.PdfArray, 0, 2*len(files))
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("writing embedded files: %w", err)
		}
		ref, err := w.writeFile(ctx, f)
		if err != nil {
			return nil, fmt.Errorf("writing embedded file %q: %w", f.Name, err)
		}
		names = append(names, textString(f.Name), ref)
	}
	return ast.PdfDict{"Names": sortedNames(names)}, nil
}

// fileProbe is how much of a file tells whether it is worth compressing: one
// whose first bytes do not lose a fiftieth is compressed already, as a
// photograph, an archive or an Office document is, and is written as it is. A
// shorter file is compressed when that makes it smaller.
const fileProbe = 128 << 10

// errNoSmaller stops the compression of a file that does not make it smaller.
var errNoSmaller = errors.New("compressed as long as it is")

// boundedWriter passes on what it is given, to at most left bytes in all.
type boundedWriter struct {
	io.Writer
	left int64
}

func (b *boundedWriter) Write(p []byte) (int, error) {
	if b.left -= int64(len(p)); b.left < 0 {
		return 0, errNoSmaller
	}
	return b.Writer.Write(p)
}

// writeFile writes f and returns the reference to its file specification
// (ISO 32000-1, 7.11.3, Table 44).
//
// The file goes from its source to the stream of the PDF as it is read. The
// stream is kept in memory while the writer keeps streams there, at most as
// long as the file, and is otherwise made in the spool's file. A file is read a
// second time only when compressing it was started for nothing.
func (w *docWriter) writeFile(ctx context.Context, f File) (ast.PdfIndirectRef, error) {
	src, err := f.Open(ctx)
	if err != nil {
		return ast.PdfIndirectRef{}, err
	}
	// The file identifier tells documents that differ by a file apart.
	w.hashBytes([]byte(f.Name))
	w.hashBytes([]byte(f.Desc))
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(f.Size)) //nolint:gosec // checkFiles refuses a negative size
	w.id.Write(n[:])                                 // hash.Hash writes never fail
	read := &countingReader{ctx: ctx, r: io.TeeReader(upTo(src, f.Size), w.id)}
	head := make([]byte, min(f.Size, fileProbe))
	if _, err := io.ReadFull(read, head); err != nil {
		return ast.PdfIndirectRef{}, fmt.Errorf("reading %d bytes: %w", f.Size, err)
	}

	// ISO 32000-1, Table 46: Size is the size of the file, not the stream's.
	dict := ast.PdfDict{"Type": ast.PdfName("EmbeddedFile"), "Params": ast.PdfDict{"Size": ast.PdfInt(f.Size)}}
	if f.MIMEType != "" {
		dict["Subtype"] = ast.PdfName(f.MIMEType)
	}
	compress := f.Size > int64(len("/Filter /FlateDecode"))
	if compress && f.Size > fileProbe {
		bound := &boundedWriter{Writer: io.Discard, left: fileProbe - fileProbe/50}
		err := w.deflate.DeflateTo(bound, bytes.NewReader(head))
		if err != nil && !errors.Is(err, errNoSmaller) {
			return ast.PdfIndirectRef{}, err
		}
		compress = err == nil
	}
	if err := w.chargeDeflate(); err != nil {
		return ast.PdfIndirectRef{}, err
	}
	var ref ast.PdfIndirectRef
	if compress {
		dict["Filter"] = ast.PdfName("FlateDecode")
		ref, err = w.fileStream(ctx, dict, f.Size, func(dst io.Writer) error {
			return w.deflate.DeflateTo(&boundedWriter{Writer: dst, left: f.Size - int64(len("/Filter /FlateDecode"))}, io.MultiReader(bytes.NewReader(head), read))
		})
		if errors.Is(err, errNoSmaller) {
			delete(dict, "Filter")
			if _, err := io.Copy(io.Discard, read); err != nil {
				return ast.PdfIndirectRef{}, err
			}
			if err := read.whole(f.Size); err != nil {
				return ast.PdfIndirectRef{}, err
			}
			if src, err = f.Open(ctx); err != nil {
				return ast.PdfIndirectRef{}, err
			}
			read = &countingReader{ctx: ctx, r: upTo(src, f.Size)}
			ref, err = w.fileStream(ctx, dict, f.Size, func(dst io.Writer) error {
				_, err := io.Copy(dst, read)
				return err
			})
		}
	} else {
		ref, err = w.fileStream(ctx, dict, f.Size, func(dst io.Writer) error {
			_, err := io.Copy(dst, io.MultiReader(bytes.NewReader(head), read))
			return err
		})
	}
	if err != nil {
		return ast.PdfIndirectRef{}, err
	}
	if err := read.whole(f.Size); err != nil {
		return ast.PdfIndirectRef{}, err
	}

	spec := ast.PdfDict{"Type": ast.PdfName("Filespec"), "F": ast.PdfString(f.Name), "EF": ast.PdfDict{"F": ref}}
	if enc, ok := document.EncodePdfDocString(f.Name); ok {
		// F is no text string: it takes no UTF-16 (ISO 32000-1, 7.11.2).
		spec["F"] = enc
	}
	if f.Desc != "" && w.version != Version14 && w.version != Version15 {
		spec["Desc"] = textString(f.Desc)
	}
	if w.version == Version17 || w.version == Version20 {
		// ISO 32000-1, Table 44: UF is a PDF 1.7 entry.
		spec["UF"] = textString(f.Name)
	}
	return w.alloc.Alloc(spec), nil
}

// fileStream queues the stream of dict and the bytes write writes, at most
// size of them, and returns the reference to it.
func (w *docWriter) fileStream(ctx context.Context, dict ast.PdfDict, size int64, write func(io.Writer) error) (ast.PdfIndirectRef, error) {
	if w.hold < 0 || size <= w.hold-w.held {
		if err := w.mem.ChargeUnits(size, 1, "an embedded file"); err != nil {
			return ast.PdfIndirectRef{}, err
		}
		defer w.mem.Release(size)
		var buf bytes.Buffer
		// io.Copy asks the buffer for room past the last byte.
		buf.Grow(int(min(size, 1<<30)) + bytes.MinRead) // fits int: 1 GiB and little more
		if err := write(&buf); err != nil {
			return ast.PdfIndirectRef{}, err
		}
		data := buf.Bytes()
		if int64(len(data)) < size/2 {
			data = slices.Clip(bytes.Clone(data)) // the buffer is mostly room
		}
		ref := w.alloc.Alloc(ast.NewStream(dict, data))
		return ref, w.spill(ctx)
	}
	blob, err := w.spool.Write(write)
	if err != nil {
		return ast.PdfIndirectRef{}, err
	}
	if err := w.mem.ChargeOutput(blob.Len(), "an embedded file"); err != nil {
		return ast.PdfIndirectRef{}, err
	}
	ref := w.alloc.Alloc(blob.Stream(dict))
	w.shared[ref.ObjectNum] = true
	return ref, nil
}

// upTo returns a reader of the bytes of r up to one past size, enough to tell
// that r holds more.
func upTo(r io.Reader, size int64) io.Reader {
	if size == math.MaxInt64 {
		return r
	}
	return io.LimitReader(r, size+1)
}

// countingReader counts the bytes read through it, and fails once ctx ends.
type countingReader struct {
	ctx context.Context //nolint:containedctx // the reader does not outlive the call to writeFile
	r   io.Reader
	n   int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// whole fails unless c read the size bytes of its file.
func (c *countingReader) whole(size int64) error {
	if c.n != size {
		return fmt.Errorf("%w: %d bytes read of a file of %d", ErrInvalidFile, c.n, size)
	}
	return nil
}
