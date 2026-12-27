package office

import (
	"archive/zip"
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

// DefaultMaxEntryBytes caps one inflated entry of a package, OOXML and
// OpenDocument alike: the bound litho puts on one decoded PDF stream, 256
// MiB. Anti-DoS guard, not spec-mandated: the content.xml or document.xml
// of a thousand-page document stays under 20 MiB, and a deflate stream
// inflates up to about a thousand times its size.
const DefaultMaxEntryBytes = limits.DefaultMaxStreamBytes

// MaxPackageBytes caps the uncompressed bytes the reads of one package take
// together, 512 MiB, so a zip bomb of many entries each under
// [DefaultMaxEntryBytes] cannot exhaust memory. Anti-DoS guard, not
// spec-mandated: two entries at the cap of one.
const MaxPackageBytes = 2 * DefaultMaxEntryBytes

// ReadEntry reads rc, the package entry name of compressed bytes, whole. The
// caps of the package bound what it inflates to and the memory budget what it
// adds: past the bytes mem has left, or past compressed when that is more, it
// refuses the conversion. The bytes are not charged, for the caller to charge
// what it keeps of them.
//
// A deflate stream inflates to about 1,032 times its size at most, and a real
// entry can come close: a drawing of one repeated record does. No ratio is
// refused for itself.
//
// # Corpus evidence
//
//   - libreoffice/docx layout/tdf109137.docx: word/media/image1.emf, a
//     drawing of 1.3 MB, is stored in 1,601 bytes.
func ReadEntry(mem *limits.Budget, rc io.Reader, name string, compressed uint64) ([]byte, error) {
	if mem == nil {
		return io.ReadAll(rc)
	}
	limit := mem.Limits().MaxConvertMemoryBytes
	room := max(limit-mem.Held(), int64(min(compressed, DefaultMaxEntryBytes))) //nolint:gosec // fits int64: at most DefaultMaxEntryBytes
	data, err := io.ReadAll(io.LimitReader(rc, room+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > room {
		return nil, mem.Refuse(fmt.Errorf("%w: inflating the package entry %s would pass the limit of %d bytes", limits.ErrMemoryBudget, warn.Shown(name), limit))
	}
	return data, nil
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
			sum += f.CompressedSize64
			if sum > uint64(maxBytes) {
				return limits.InputPast(maxBytes, fmt.Errorf("%w: the parts the conversion parses take more than %d bytes", limits.ErrInputTooLarge, maxBytes))
			}
		}
	}
	return nil
}
