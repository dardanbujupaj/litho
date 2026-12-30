package office

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// MaxPackageEntries caps the entries of a package at 65,536, OOXML and
// OpenDocument alike. A DOCX or ODT holds a few dozen, one with many images
// a few hundred. Anti-DoS guard, not spec-mandated: APPNOTE.TXT allows 2^64
// in ZIP64, and every entry costs a central directory record read up
// front.
const MaxPackageEntries = 1 << 16

// EntryRoom returns how many bytes one entry of a package may inflate to,
// read whole or as it inflates: [models.Limits.MaxConvertMemoryBytes], for
// a document's parts hold most of their bytes in what the conversion keeps
// of them, and the bound litho puts on one decoded PDF stream without a
// budget. A deflate stream inflates up to about a thousand times its size,
// and the comments and white space of a part cost nothing but time.
func EntryRoom(mem *limits.Budget) int64 {
	if mem == nil {
		return limits.DefaultMaxStreamBytes
	}
	return mem.Limits().MaxConvertMemoryBytes
}

// EntryTooLarge refuses the conversion for the package entry name, which
// inflates past [EntryRoom].
func EntryTooLarge(mem *limits.Budget, name string) error {
	return mem.Refuse(fmt.Errorf("%w: inflating the package entry %s would pass the limit of %d bytes", limits.ErrMemoryBudget, warn.Shown(name), EntryRoom(mem)))
}

// ReadEntry reads rc, the package entry name of compressed bytes, whole; size
// is what its header declares, 0 for unknown, a hint alone. The bytes are
// charged to the memory budget as they are read, which bounds what the entry
// adds: past the bytes mem has left, or past compressed when that is more, it
// refuses the conversion. The charge is given back on return, for the caller to
// charge what it keeps of them. It returns ctx's error when ctx ends first.
//
// A deflate stream inflates to about 1,032 times its size at most, and a real
// entry can come close: a drawing of one repeated record does. No ratio is
// refused for itself.
//
// # Corpus evidence
//
//   - libreoffice/docx layout/tdf109137.docx: word/media/image1.emf, a
//     drawing of 1.3 MB, is stored in 1,601 bytes.
func ReadEntry(ctx context.Context, mem *limits.Budget, rc io.Reader, name string, compressed, size uint64) ([]byte, error) {
	data, held, err := HoldEntry(ctx, mem, rc, name, compressed, size)
	mem.Release(held)
	return data, err
}

// maxDeflateRatio is the most bytes a byte of a deflate stream inflates to,
// rounded up: a match of 258 bytes takes two bits (RFC 1951, 3.2).
const maxDeflateRatio = 1032

// HoldEntry is [ReadEntry] for a caller that keeps the bytes: their charge,
// held, is the caller's to give back.
func HoldEntry(ctx context.Context, mem *limits.Budget, rc io.Reader, name string, compressed, size uint64) (data []byte, held int64, err error) {
	return Hold(ctx, mem, rc, "the package entry "+warn.Shown(name), compressed, size)
}

// Hold reads r whole as [HoldEntry] does, what naming its bytes in a refusal.
func Hold(ctx context.Context, mem *limits.Budget, r io.Reader, what string, stored, size uint64) (data []byte, held int64, err error) {
	defer func() {
		if err != nil {
			mem.Release(held)
			data, held = nil, 0
		}
	}()
	least := int64(min(stored, limits.DefaultMaxStreamBytes)) //nolint:gosec // fits int64: at most DefaultMaxStreamBytes
	left := max(EntryRoom(mem)-mem.Held(), 0)
	charged := left >= least
	grow := func(n int64) error {
		if !charged {
			// Nothing past the bytes of the source that holds them, which are
			// charged.
			if n > least {
				return mem.Refuse(fmt.Errorf("%w: holding %s would pass the limit of %d bytes", limits.ErrMemoryBudget, what, EntryRoom(mem)))
			}
			return nil
		}
		if mem == nil && n > left {
			return fmt.Errorf("%w: %s takes more than %d bytes", limits.ErrInputTooLarge, what, left)
		}
		if err := mem.Charge(n-held, what); err != nil {
			return err
		}
		held = n
		return nil
	}
	room := max(left, least)
	n := min(int64(min(size, uint64(room))), least*maxDeflateRatio) //nolint:gosec // fits: room is at least 0, and least under 2^28
	n = min(max(n, bytes.MinRead), room)
	if err := grow(n); err != nil {
		return nil, held, err
	}
	// One byte more than was declared tells the end without a larger buffer.
	data = make([]byte, 0, n+1)
	for {
		if err := ctx.Err(); err != nil {
			return nil, held, err
		}
		k, err := r.Read(data[len(data):cap(data)])
		data = data[:len(data)+k]
		// io.EOF alone ends the data: a failed read may wrap it.
		if err == io.EOF && int64(len(data)) <= n {
			return data, held, nil
		}
		if err != nil && err != io.EOF {
			return nil, held, err
		}
		if len(data) == cap(data) {
			if charged && mem != nil {
				room = EntryRoom(mem) - mem.Held() + held // others may have given back memory
			}
			n = min(max(2*n, 1), max(room, n+1))
			if err := grow(n); err != nil {
				return nil, held, err
			}
			data = append(make([]byte, 0, n+1), data...)
			if err != nil {
				return data, held, nil
			}
		}
	}
}

// minPaddedPart and paddedShare bound what [PaddedPart] reports: a part of at
// least minPaddedPart inflated bytes whose tree is charged at most one byte in
// paddedShare of them.
const (
	minPaddedPart = 1 << 20
	paddedShare   = 16
)

// PaddedPart reports whether a part of n inflated bytes is mostly white space,
// comments and markup its tree, whose charge h holds, keeps nothing of. A package
// keeps the tree of such a part, for one that names it many times would inflate
// it as many times: a thousandth of its bytes is enough to store it. A nil h is
// a part that left no tree.
func PaddedPart(n int64, h *TreeHold) bool {
	return n >= minPaddedPart && (h == nil || h.held <= n/paddedShare)
}

// passedExtensions are the extensions of the parts a package conversion
// does not parse as a document: pictures, written as they are or decoded
// within the picture caps, embedded fonts, embedded objects and media.
// Every other part counts as parsed ([ParsedPart]).
var passedExtensions = map[string]bool{
	"jpg": true, "jpeg": true, "jpe": true, "jfif": true, "png": true, "gif": true, "bmp": true,
	"dib": true, "tif": true, "tiff": true, "emf": true, "wmf": true, "emz": true, "wmz": true,
	"wdp": true, "jxr": true, "hdp": true, "webp": true, "ico": true, "pcx": true, "pict": true,
	"odttf": true, "ttf": true, "otf": true, "fntdata": true, "bin": true, "ole": true,
	"mp3": true, "mp4": true, "m4a": true, "wav": true, "wma": true, "wmv": true, "avi": true, "mov": true,
	"ttc": true, "otc": true, "woff": true, "woff2": true,
	"m4v": true, "ogg": true, "oga": true, "ogv": true, "opus": true, "webm": true,
}

// ParsedPart reports whether the package entry name is one a conversion
// parses as a part of the document (XML, relationships, VML, text), as
// opposed to a picture, a font, an embedded object or a medium it reads
// as a file.
func ParsedPart(name string) bool {
	ext := path.Ext(name)
	if ext == "" {
		return true
	}
	return !passedExtensions[strings.ToLower(ext[1:])]
}

// CheckWholeSource fails with [limits.ErrInputTooLarge] when a source of
// size bytes that is no zip package, and so is read and parsed whole (a
// compound file, a flat XML document), passes maxBytes; zero or less checks
// nothing.
func CheckWholeSource(size, maxBytes int64) error {
	if maxBytes > 0 && size > maxBytes {
		return limits.SourceTooLong(maxBytes)
	}
	return nil
}

// CheckParsedBytes fails with [limits.ErrInputTooLarge] when the
// compressed bytes of the parsed entries of files ([ParsedPart]), as the
// package's central directory states them, pass maxBytes; zero or less
// checks nothing. A directory that states more than its entries hold is
// refused for what it states, as a reader of those entries would fail.
func CheckParsedBytes(files []*zip.File, maxBytes int64) error {
	if maxBytes <= 0 {
		return nil
	}
	var sum uint64
	for _, f := range files {
		if ParsedPart(f.Name) {
			// Compared before the sum, which a ZIP64 size would wrap around.
			if f.CompressedSize64 > uint64(maxBytes)-sum {
				return limits.InputPast(maxBytes, fmt.Errorf("%w: the parts the conversion parses take more than %d bytes", limits.ErrInputTooLarge, maxBytes))
			}
			sum += f.CompressedSize64
		}
	}
	return nil
}
