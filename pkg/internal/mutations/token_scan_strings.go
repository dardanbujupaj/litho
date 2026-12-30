package mutations

import (
	"bytes"

	"github.com/gotenberg/litho/pkg/internal/core/lexer"
)

// writtenStrings returns a content stream that shows, with Tj and TJ, every
// string written in runs, pieces of the decoded data of one: the operands of
// its operators, the strings of its arrays, together, and those of its property
// lists. It reads the strings and the brackets around them, and no operator, so
// it finds the strings of a stream a content parser gives up on or reads only
// the start of: an array or a string left open, an operator inside an array, a
// stray bracket. What it returns has none of these faults.
//
// A string is read as every reader does (ISO 32000-1, 7.3.4), a hexadecimal one
// past the characters that are no digit. What such a character may have run
// into the string is read on its own as well, and so is what follows a literal
// string nothing closes, which takes the rest of the data: from there on, each
// parenthesis begins a string that the next one ends. The work is linear in the
// data.
func writtenStrings(runs [][]byte) []byte {
	var w stringWriter
	for _, run := range runs {
		w.read(run)
	}
	w.closeArray()
	return append(w.out, w.aside...)
}

// stringWriter writes the stream [writtenStrings] returns.
type stringWriter struct {
	out []byte
	// aside holds the strings read a second way, kept out of the arrays.
	aside []byte
	// inArray is set between a "[" and the "]" that closes it, or the next "[".
	inArray bool
}

func (w *stringWriter) read(data []byte) {
	// open is set past a literal string nothing closes.
	open := false
	// hexEnd is where the last hexadecimal string that holds a character that
	// is no digit ends. The strings before it are read aside.
	hexEnd := 0
	for i := 0; i < len(data); i++ {
		aside := i < hexEnd
		switch data[i] {
		case '\\':
			// What it escapes begins no string of its own.
			if open || aside {
				i++
			}
		case '%':
			if !open && !aside {
				i += lineLength(data[i:]) - 1
			}
		case '[':
			if !aside {
				w.closeArray()
				w.inArray = true
				w.out = append(w.out, '[')
			}
		case ']':
			if !aside {
				w.closeArray()
			}
		case '(':
			if !open && !aside {
				if n := literalLength(data[i:]); n > 0 {
					w.show(false, data[i:i+n])
					i += n - 1
					continue
				}
				open = true
			}
			w.show(aside, []byte("("), data[i+1:i+1+openLength(data[i+1:])], []byte(")"))
		case '<':
			if i+1 < len(data) && data[i+1] == '<' {
				i++
				continue
			}
			end := i + 1
			for end < len(data) && (isHexDigit(data[end]) || lexer.IsWhitespace(data[end])) {
				end++
			}
			digits := data[i+1 : end]
			if !aside && end < len(data) && data[end] != '>' {
				w.show(true, []byte("<"), digits, []byte(">"))
				hexEnd = len(data)
				if n := bytes.IndexByte(data[end:], '>'); n >= 0 {
					hexEnd = end + n
				}
				digits = hexDigits(data[i+1 : hexEnd])
			}
			w.show(aside, []byte("<"), digits, []byte(">"))
			i = end - 1
		}
	}
}

// closeArray ends the array being written, if one is.
func (w *stringWriter) closeArray() {
	if w.inArray {
		w.out = append(w.out, "]TJ\n"...)
	}
	w.inArray = false
}

// show writes the string whose parts, its delimiters among them, str holds.
func (w *stringWriter) show(aside bool, str ...[]byte) {
	to := &w.out
	if aside {
		to = &w.aside
	}
	for _, part := range str {
		*to = append(*to, part...)
	}
	if aside || !w.inArray {
		*to = append(*to, "Tj\n"...)
	}
}

// openLength returns the length of the string text data begins with, up to the
// first parenthesis or to the end of data, a backslash that escapes nothing left
// out.
func openLength(data []byte) int {
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '(', ')':
			return i
		case '\\':
			if i+1 == len(data) {
				return i
			}
			i++
		}
	}
	return len(data)
}

// hexDigits returns the digits of data.
func hexDigits(data []byte) []byte {
	var digits []byte
	for _, c := range data {
		if isHexDigit(c) {
			digits = append(digits, c)
		}
	}
	return digits
}

// literalLength returns the length of the literal string data begins with, its
// parentheses included, or 0 when nothing closes it.
func literalLength(data []byte) int {
	nesting := 0
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '(':
			nesting++
		case ')':
			if nesting--; nesting == 0 {
				return i + 1
			}
		}
	}
	return 0
}

// lineLength returns the length of the line data begins with, its end
// included.
func lineLength(data []byte) int {
	if n := bytes.IndexAny(data, "\r\n"); n >= 0 {
		return n + 1
	}
	return len(data)
}

func isHexDigit(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}
