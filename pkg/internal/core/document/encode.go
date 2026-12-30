package document

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// EncodePdfString encodes s as a PDF text string.
//
// Per ISO 32000-1, 7.9.2.2 a text string is either PDFDocEncoding or UTF-16BE
// with a leading byte order mark, and nothing else: a Go string's raw UTF-8
// bytes are neither.
//
// PDFDocEncoding is preferred when every rune is representable, because it is
// half the size and what most producers emit. Anything else, including a rune
// that would land on a byte Table D.2 leaves undefined, forces UTF-16BE: that
// form can carry every rune, so falling back is never lossy. Each byte of s
// that is not part of valid UTF-8 is written as U+FFFD.
//
// PDFDocEncoding bytes that also form UTF-8 with a multi-byte sequence take
// UTF-16BE as well: [DecodePdfString] reads such bytes as UTF-8, for the
// producers that write it unmarked. "CAFÉ’S" is one: its C9h 90h is the UTF-8
// of U+0250. So do those that start as a mark of another encoding does: "þÿ" is
// FEh FFh, and what follows would read as UTF-16.
func EncodePdfString(s string) ast.PdfString {
	b, ok := encodePdfDocEncoding(s)
	if !ok || startsWithMark(b) || utf8.ValidString(b) && utf8.RuneCountInString(b) != len(b) {
		return ast.PdfString(encodeUTF16BE(s))
	}
	return ast.PdfString(b)
}

// startsWithMark reports whether b starts with a mark [DecodePdfString] reads
// as that of UTF-16BE, UTF-16LE or UTF-8.
func startsWithMark(b string) bool {
	return strings.HasPrefix(b, "\xFE\xFF") || strings.HasPrefix(b, "\xFF\xFE") || strings.HasPrefix(b, "\xEF\xBB\xBF")
}

// EncodePdfDocString renders s in PDFDocEncoding, reporting whether every rune
// was representable.
//
// Use it for the byte-oriented strings that are NOT text strings and so may not
// take the UTF-16BE form: a file specification's /F is one (ISO 32000-1,
// 7.11.2), where the Unicode spelling belongs in the companion /UF. Callers
// keep their own bytes when the answer is false.
func EncodePdfDocString(s string) (ast.PdfString, bool) {
	b, ok := encodePdfDocEncoding(s)
	if !ok {
		return "", false
	}
	return ast.PdfString(b), true
}

// encodePdfDocEncoding renders s in PDFDocEncoding, reporting whether every
// rune was representable.
func encodePdfDocEncoding(s string) (string, bool) {
	// The runes are checked and counted first: a string that takes the
	// UTF-16BE form allocates nothing here, and one that does not is built at
	// its exact size.
	n := 0
	for _, r := range s {
		if _, ok := pdfDocByte(r); !ok {
			return "", false
		}
		n++
	}
	if n == len(s) {
		// All ASCII, so each byte is its own encoding. The clone keeps the
		// result from holding on to a larger string that s is a slice of.
		return strings.Clone(s), true
	}
	var out strings.Builder
	out.Grow(n)
	for _, r := range s {
		b, _ := pdfDocByte(r)
		out.WriteByte(b)
	}
	return out.String(), true
}

// pdfDocByte returns the PDFDocEncoding byte for r.
//
// The mapping is the inverse of the decode path: printable ASCII and
// U+00A1-U+00FF pass through, HT/LF/FF/CR are the four low controls Table D.2
// defines, and [pdfDocEncoding] covers the bytes whose meaning differs from
// Latin-1. U+00A0 does not pass through: Table D.2 puts the euro sign at 0xA0
// and has no no-break space. Nor does U+00AD SOFT HYPHEN: ISO 32000-2 Table
// D.2 leaves 0xAD undefined, so a reader may drop the byte or read it as
// anything, where the UTF-16BE form reads the same everywhere. Every other
// rune is reported unrepresentable, which is the safe answer:
// [EncodePdfString] then writes UTF-16BE, which can carry anything.
func pdfDocByte(r rune) (byte, bool) {
	switch {
	case r >= 0x20 && r <= 0x7E:
		return byte(r), true
	case r == '\t' || r == '\n' || r == '\f' || r == '\r':
		return byte(r), true
	case r >= 0xA1 && r <= 0xFF && r != 0xAD:
		return byte(r), true
	}
	b, ok := pdfDocBytes[r]
	return b, ok
}

// pdfDocBytes is [pdfDocEncoding] reversed, for the encoder.
var pdfDocBytes = func() map[rune]byte {
	m := make(map[rune]byte, len(pdfDocEncoding))
	for b, r := range pdfDocEncoding {
		m[r] = b
	}
	return m
}()

// encodeUTF16BE renders s as UTF-16BE preceded by the byte order mark ISO
// 32000-1, 7.9.2.2 requires for the form.
func encodeUTF16BE(s string) string {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	var out strings.Builder
	out.Grow(2 + 2*n)
	out.WriteByte(utf16BEBom0)
	out.WriteByte(utf16BEBom1)
	var units [2]uint16
	for _, r := range s {
		for _, u := range utf16.AppendRune(units[:0], r) {
			// Both halves are masked to 8 bits before the conversion, so
			// neither can overflow a byte.
			out.WriteByte(byte((u >> 8) & 0xFF))
			out.WriteByte(byte(u & 0xFF))
		}
	}
	return out.String()
}
