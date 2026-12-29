package ast

import (
	"context"
	"io"
	"slices"
	"strconv"
)

// PdfObject is the base interface for all PDF object types.
//
// A nil PdfObject in an array or a dictionary is written as null, as [PdfNull]
// is. A type switch tells the two apart, and a key holding either is still in
// its map.
//
// String is for messages and keys, not PDF syntax: it escapes neither names nor
// strings and leaves out the data of a stream. The writer package serializes
// objects.
//
// Concurrent reads of an object are safe. Copies of an array, a dictionary or a
// stream share what they hold, so don't modify one that another goroutine may
// be reading.
type PdfObject interface {
	IsPdfObject()
	String() string
}

// PdfNull represents the PDF null object.
type PdfNull struct{}

// IsPdfObject marks PdfNull as a PDF object.
func (PdfNull) IsPdfObject() {}

// String returns the string representation of PdfNull.
func (PdfNull) String() string {
	return "null"
}

// PdfBool represents a PDF boolean object.
type PdfBool bool

// IsPdfObject marks PdfBool as a PDF object.
func (PdfBool) IsPdfObject() {}

// String returns the string representation of PdfBool.
func (b PdfBool) String() string {
	if b {
		return "true"
	}
	return "false"
}

// PdfInt represents a PDF integer object.
type PdfInt int64

// IsPdfObject marks PdfInt as a PDF object.
func (PdfInt) IsPdfObject() {}

// String returns the string representation of PdfInt.
func (i PdfInt) String() string {
	return strconv.FormatInt(int64(i), 10)
}

// PdfReal represents a PDF real number object.
type PdfReal float64

// IsPdfObject marks PdfReal as a PDF object.
func (PdfReal) IsPdfObject() {}

// String returns the string representation of PdfReal.
func (r PdfReal) String() string {
	return strconv.FormatFloat(float64(r), 'g', -1, 64)
}

// PdfName represents a PDF name object. The value holds the name itself,
// without the leading slash and #xx escapes that spell it in a PDF file.
type PdfName string

// IsPdfObject marks PdfName as a PDF object.
func (PdfName) IsPdfObject() {}

// String returns the string representation of PdfName.
func (n PdfName) String() string {
	return "/" + string(n)
}

// PdfString represents a PDF string object. The value holds the bytes of the
// string, not the literal or hexadecimal syntax that spells them.
type PdfString string

// IsPdfObject marks PdfString as a PDF object.
func (PdfString) IsPdfObject() {}

// String returns the string representation of PdfString.
func (s PdfString) String() string {
	return "(" + string(s) + ")"
}

// PdfArray represents a PDF array object.
type PdfArray []PdfObject

// IsPdfObject marks PdfArray as a PDF object.
func (PdfArray) IsPdfObject() {}

// String returns the string representation of PdfArray.
func (a PdfArray) String() string {
	// Not a buffer on the stack: the recursion moves it to the heap.
	return string(appendArray(make([]byte, 0, 64), a))
}

// appendObject appends what obj.String returns, or null for a nil obj. It
// appends the common types in place: a string for each value an array or a
// dictionary holds would be copied again at every level above it.
func appendObject(b []byte, obj PdfObject) []byte {
	switch v := obj.(type) {
	case nil:
		return append(b, "null"...)
	case PdfInt:
		return strconv.AppendInt(b, int64(v), 10)
	case PdfReal:
		return strconv.AppendFloat(b, float64(v), 'g', -1, 64)
	case PdfName:
		return append(append(b, '/'), v...)
	case PdfString:
		return append(append(append(b, '('), v...), ')')
	case PdfIndirectRef:
		return appendRef(b, v)
	case PdfArray:
		return appendArray(b, v)
	case PdfDict:
		return appendDict(b, v)
	default:
		return append(b, v.String()...)
	}
}

func appendArray(b []byte, a PdfArray) []byte {
	b = append(b, '[')
	for i, obj := range a {
		if i > 0 {
			b = append(b, ' ')
		}
		b = appendObject(b, obj)
	}
	return append(b, ']')
}

// PdfDict represents a PDF dictionary object.
type PdfDict map[PdfName]PdfObject

// IsPdfObject marks PdfDict as a PDF object.
func (PdfDict) IsPdfObject() {}

// String returns the string representation of PdfDict with sorted keys
// for deterministic output.
func (d PdfDict) String() string {
	// Not a buffer on the stack: the recursion moves it to the heap.
	return string(appendDict(make([]byte, 0, 64), d))
}

func appendDict(b []byte, d PdfDict) []byte {
	keys := make([]PdfName, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	b = append(b, "<<"...)
	for i, k := range keys {
		if i > 0 {
			b = append(b, ' ')
		}
		b = append(append(b, '/'), k...)
		b = appendObject(append(b, ' '), d[k])
	}
	return append(b, ">>"...)
}

// PdfIndirectRef represents a PDF indirect reference object.
type PdfIndirectRef struct {
	ObjectNum int
	GenNum    int
}

// IsPdfObject marks PdfIndirectRef as a PDF object.
func (PdfIndirectRef) IsPdfObject() {}

// String returns the string representation of PdfIndirectRef.
func (r PdfIndirectRef) String() string {
	var buf [48]byte
	return string(appendRef(buf[:0], r))
}

func appendRef(b []byte, r PdfIndirectRef) []byte {
	b = strconv.AppendInt(b, int64(r.ObjectNum), 10)
	b = strconv.AppendInt(append(b, ' '), int64(r.GenNum), 10)
	return append(b, " R"...)
}

// PdfStream represents a PDF stream object. Its data stays with a loader until
// [PdfStream.Bytes] asks for it.
//
// A copy shares the dictionary and the loader, so a loader that memoizes shares
// its cache with every copy and holds it while any of them is reachable.
// PdfStream adds no locking: several goroutines may read a stream when the
// functions given to its constructor allow it.
type PdfStream struct {
	Dict PdfDict
	open func(context.Context) ([]byte, error) // lazy loader of the bytes, see [PdfStream.Bytes]
	size int64                                 // see [PdfStream.DataSize]
	// more holds the other ways of reading the bytes, nil for most streams:
	// a stream is boxed in every object that holds it, and stays a word
	// smaller without them.
	more *streamReads
}

// streamReads holds a stream's other ways of reading its bytes.
type streamReads struct {
	// unkept returns what open returns and keeps nothing new, nil when open
	// keeps nothing itself; see [PdfStream.UnkeptLoader].
	unkept func(context.Context) ([]byte, error)
	// kept reports whether open keeps the bytes by now, nil with unkept.
	kept func() bool
	// reader returns a reader of the size bytes open returns, nil for a
	// stream read whole; see [PdfStream.Reader].
	reader func() io.Reader
}

// NewStream creates a [PdfStream] of data already in memory. The stream keeps
// data without copying it: don't modify it afterwards.
func NewStream(dict PdfDict, data []byte) PdfStream {
	return PdfStream{Dict: dict, open: func(context.Context) ([]byte, error) { return data, nil }, size: int64(len(data))}
}

// NewLazyStream creates a [PdfStream] that reads its raw bytes through loader
// on each call to [PdfStream.Bytes]. The stream memoizes nothing: a loader
// that keeps nothing itself runs again on every call.
func NewLazyStream(dict PdfDict, loader func(context.Context) ([]byte, error)) PdfStream {
	return PdfStream{Dict: dict, open: loader}
}

// NewLazyStreamSized is [NewLazyStream] for a loader that returns at most
// size raw bytes, which [PdfStream.DataSize] reports.
func NewLazyStreamSized(dict PdfDict, size int64, loader func(context.Context) ([]byte, error)) PdfStream {
	return PdfStream{Dict: dict, open: loader, size: size}
}

// NewLazyStreamKept is [NewLazyStreamSized] for a loader that keeps the bytes
// it reads. unkept returns the same bytes and keeps none that loader has not
// kept already. kept reports whether loader has kept them.
func NewLazyStreamKept(dict PdfDict, size int64, loader, unkept func(context.Context) ([]byte, error), kept func() bool) PdfStream {
	return PdfStream{Dict: dict, open: loader, size: size, more: &streamReads{unkept: unkept, kept: kept}}
}

// NewLazyStreamReader is [NewLazyStreamSized] for bytes that can also be read
// in pieces. loader returns exactly size bytes, and each call to reader returns
// a new reader of them.
func NewLazyStreamReader(dict PdfDict, size int64, loader func(context.Context) ([]byte, error), reader func() io.Reader) PdfStream {
	return PdfStream{Dict: dict, open: loader, size: size, more: &streamReads{reader: reader}}
}

// Reader returns a reader of the bytes [PdfStream.Bytes] returns, for a caller
// that copies them without holding them whole. It returns false for a stream
// not made by [NewLazyStreamReader], which is read whole.
func (s PdfStream) Reader() (io.Reader, bool) {
	if s.more == nil || s.more.reader == nil {
		return nil, false
	}
	return s.more.reader(), true
}

// UnkeptLoader returns a loader of the bytes [PdfStream.Bytes] returns. For a
// stream made by [NewLazyStreamKept] it is the unkept function, so a copy that
// loads through it holds no more than the copied stream does, however long the
// copy lives. For any other stream it is Bytes.
func (s PdfStream) UnkeptLoader() func(context.Context) ([]byte, error) {
	if s.more != nil && s.more.unkept != nil {
		return s.more.unkept
	}
	return s.Bytes
}

// Kept reports whether the loader of a stream made by [NewLazyStreamKept] has
// kept the stream's raw bytes. It is false for any other stream.
func (s PdfStream) Kept() bool {
	return s.more != nil && s.more.kept != nil && s.more.kept()
}

// DataSize returns the size of the stream's raw bytes without reading them: the
// length of the data given to [NewStream], or the size given to a constructor
// that takes one, which [PdfStream.Bytes] does not exceed. It returns 0 for a
// stream made by [NewLazyStream].
func (s PdfStream) DataSize() int64 {
	return s.size
}

// Bytes returns the raw stream bytes (after decryption, before filter
// decoding) and the loader's error, if any. Don't modify them: the stream may
// hand the same slice to every caller. The zero PdfStream returns nil, nil.
func (s PdfStream) Bytes(ctx context.Context) ([]byte, error) {
	if s.open == nil {
		return nil, nil
	}
	return s.open(ctx)
}

// IsPdfObject marks PdfStream as a PDF object.
func (PdfStream) IsPdfObject() {}

// String returns the dictionary and a placeholder for the data, which it does
// not read.
func (s PdfStream) String() string {
	return s.Dict.String() + "\nstream\n<...>\nendstream"
}
