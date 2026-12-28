package rtf

import "unicode/utf16"

// maxFallback caps the characters a \uc declares after each \u. Anti-DoS
// guard, not spec-mandated: a character of any code page has at most four
// bytes.
const maxFallback = 16

// Fallback returns the count a \uc of value v declares.
func Fallback(v int) int { return min(max(v, 0), maxFallback) }

// Text puts text together from the bytes, the \u escapes and the characters
// of an RTF source. Bytes gather until a character of another charset or
// kind comes, so that the bytes of one character are decoded together
// however the source splits them.
//
// A Text is not safe for concurrent use.
type Text struct {
	// Decode returns bytes of a charset (see [FontCharset]) as UTF-8.
	Decode func(b []byte, charset string) string
	// Write takes the text, in order.
	Write func(s string)

	run     []byte
	charset string
	// drop counts the characters left to pass over after a \u.
	drop int
	// high is the first half of a surrogate pair, 0 for none.
	high rune
}

// Boundary ends the characters a \u stands for: a group starts or ends (RTF
// 1.9.1, Unicode RTF).
func (t *Text) Boundary() { t.drop = 0 }

// Bytes adds text of charset. It reports whether any of it is the
// document's, not the stand-in of a \u.
func (t *Text) Bytes(b []byte, charset string) bool {
	if b = t.Drop(b); len(b) == 0 {
		return false
	}
	if charset != t.charset {
		t.Flush()
		t.charset = charset
	}
	t.run = append(t.run, b...)
	return true
}

// Drop returns b without the characters a \u before it has stand-ins for.
func (t *Text) Drop(b []byte) []byte {
	n := min(t.drop, len(b))
	t.drop -= n
	return b[n:]
}

// Pass reads a \u whose character is not the document's text: its fallback
// characters are passed over.
func (t *Text) Pass(fallback int) { t.drop = fallback }

// Unicode adds the character of a \u: a unit of UTF-16, negative past
// 32,767. The fallback characters after it are passed over.
func (t *Text) Unicode(v, fallback int) {
	t.drop = fallback
	c := rune(v & 0xFFFF)
	switch {
	case c >= 0xD800 && c < 0xDC00:
		t.high = c
		return
	case c >= 0xDC00 && c < 0xE000:
		c = utf16.DecodeRune(t.high, c)
	}
	t.high = 0
	if c != 0 {
		t.Flush()
		t.Write(string(c))
	}
}

// breaks are the control words that end a cell, a row, a line, a paragraph, a
// section, a column or a page, or move to a tab stop.
var breaks = map[string]bool{
	"cell": true, "nestcell": true, "row": true, "nestrow": true, "line": true, "lbr": true, "par": true, "sect": true,
	"column": true, "page": true, "tab": true,
}

// Stands reports whether the control word read now, "" for a symbol, is a
// stand-in of a \u, which passes over it (RTF 1.9.1, Unicode RTF: a control
// word counts as one character). A word that breaks the text stands for no
// character: it says that the source left the stand-ins out, and keeps its
// meaning.
func (t *Text) Stands(word string) bool {
	if breaks[word] {
		t.drop = 0
		return false
	}
	if t.drop > 0 {
		t.drop--
		return true
	}
	return false
}

// Character adds s, what a control word or symbol stands for.
func (t *Text) Character(s string) {
	t.Flush()
	t.Write(s)
}

// Flush writes the bytes gathered.
func (t *Text) Flush() {
	if len(t.run) > 0 {
		s := t.Decode(t.run, t.charset)
		t.run = t.run[:0]
		t.Write(s)
	}
}
