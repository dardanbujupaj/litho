package textfile

import (
	"bytes"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/transform"
)

// survey is what one pass over a text, read in pieces, tells of its encoding.
type survey struct {
	// head is the first bytes of the text, as many as the longest byte
	// order mark.
	head []byte
	// tail is the start of a character the next piece ends.
	tail []byte
	// size counts the bytes read.
	size int64
	// chars counts the characters of several bytes written in UTF-8, wrong
	// the bytes that are not UTF-8, those of tail apart.
	chars, wrong int64
	// letters counts the ASCII letters, high the bytes of 0x80 and above.
	letters, high int64
	// low counts the bytes under 0x20 at the even offsets, then at the odd
	// ones, and zeros those of them that are 0.
	low, zeros [2]int64
	// feeds counts the line feed bytes, returns the carriage returns, and
	// breaks the form feeds, those that nothing but line ends follow yet in
	// trailing.
	feeds, returns, breaks, trailing int64
}

// lay adds the line ends and the form feeds of the next piece to s.
func (s *survey) lay(piece []byte) {
	s.feeds += int64(bytes.Count(piece, []byte{'\n'}))
	s.returns += int64(bytes.Count(piece, []byte{'\r'}))
	s.trailing += int64(bytes.Count(piece, []byte{'\f'}))
	if s.trailing == 0 {
		return
	}
	if rest := bytes.TrimRight(piece, "\r\n\f"); len(rest) > 0 {
		after := int64(bytes.Count(piece[len(rest):], []byte{'\f'}))
		s.breaks, s.trailing = s.breaks+s.trailing-after, after
	}
}

// leastPages returns [Text.LeastPages] for a page of perPage lines. A line
// ends with a line feed, a carriage return or both, and one that holds form
// feeds alone takes no place.
func (s *survey) leastPages(perPage int64) int64 {
	lines := max(s.feeds, s.returns) - s.breaks - s.trailing
	return max(s.breaks, (lines+perPage-1)/perPage)
}

// read adds the next piece of the text to s.
func (s *survey) read(piece []byte) {
	if n := len(utf8Mark) - len(s.head); n > 0 {
		s.head = append(s.head, piece[:min(n, len(piece))]...)
	}
	s.lay(piece)
	high := s.high
	for i, c := range piece {
		switch {
		case c >= utf8.RuneSelf:
			s.high++
		case 'a' <= c|0x20 && c|0x20 <= 'z':
			s.letters++
		case c < ' ':
			at := (s.size + int64(i)) & 1
			s.low[at]++
			if c == 0 {
				s.zeros[at]++
			}
		}
	}
	s.size += int64(len(piece))
	for len(s.tail) > 0 && len(piece) > 0 {
		s.tail, piece = append(s.tail, piece[0]), piece[1:]
		for utf8.FullRune(s.tail) {
			s.tail = append(s.tail[:0], s.tail[s.char(s.tail):]...)
		}
	}
	// The last bytes may start a character: they wait for the next piece.
	for i := 1; i < utf8.UTFMax && i <= len(piece); i++ {
		if c := piece[len(piece)-i]; utf8.RuneStart(c) {
			if !utf8.FullRune(piece[len(piece)-i:]) {
				s.tail = append(s.tail, piece[len(piece)-i:]...)
				piece = piece[:len(piece)-i]
			}
			break
		}
	}
	if s.high == high {
		return // each byte is a character
	}
	if utf8.Valid(piece) {
		for _, c := range piece {
			if c >= 0xC0 { // the first byte of a character of several
				s.chars++
			}
		}
		return
	}
	for len(piece) > 0 {
		piece = piece[s.char(piece):]
	}
}

// char adds the first character of text to s, or its first byte when it is not
// UTF-8, and returns its length.
func (s *survey) char(text []byte) int {
	r, n := utf8.DecodeRune(text)
	switch {
	case r == utf8.RuneError && n == 1:
		s.wrong++
	case n > 1:
		s.chars++
	}
	return n
}

// invalid returns how many bytes of the text are not UTF-8.
func (s *survey) invalid() int64 { return s.wrong + int64(len(s.tail)) }

// mostlyUTF8 reports a text with more characters outside ASCII written in UTF-8
// than bytes that are not UTF-8: one a few bytes of another encoding went into,
// or one that was cut. A text in a code page holds hardly a pair of bytes that
// reads as one.
func (s *survey) mostlyUTF8() bool { return s.chars > s.invalid() }

// unmarked returns the byte order of a text in UTF-16 without a byte order
// mark, and false for any other text. In a script of few characters, such as
// the Latin and the Cyrillic one, the high byte of nearly every character lies
// under 0x20, and that of its spaces and line ends is 0. No other text holds
// such bytes at every second place: they are control characters.
func (s *survey) unmarked() (page, bool) {
	units := s.size / 2
	for high, p := range [2]page{utf16BE, utf16LE} {
		if s.zeros[high] > 0 && s.low[high] >= units-units/8 && s.low[1-high] <= units-units/4 {
			return p, true
		}
	}
	return page{}, false
}

// marked returns the encoding the byte order mark of the text names, and
// false for a text without one.
func (s *survey) marked() (page, bool) {
	switch {
	case bytes.HasPrefix(s.head, utf8Mark):
		if s.invalid() > 0 {
			return damagedUTF8, true
		}
		return page{}, true
	case bytes.HasPrefix(s.head, utf16LEMark):
		return utf16LE, true
	case bytes.HasPrefix(s.head, utf16BEMark):
		return utf16BE, true
	}
	return page{}, false
}

// check decodes a text read in pieces to tell whether it is valid in an
// encoding.
type check struct {
	t *encoding.Decoder
	// tail is the start of a character the next piece ends.
	tail    []byte
	invalid bool
	out     [4 << 10]byte
}

// read adds the next piece of the text to c.
func (c *check) read(piece []byte) { c.decode(append(c.tail, piece...), false) }

// decode decodes src, the text's end when end is set.
func (c *check) decode(src []byte, end bool) {
	for !c.invalid {
		n, m, err := c.t.Transform(c.out[:], src, end)
		c.invalid = bytes.ContainsRune(c.out[:n], utf8.RuneError)
		src = src[m:]
		if err != transform.ErrShortDst { //nolint:errorlint // a transformer returns the sentinel itself
			break
		}
	}
	c.tail = append(c.tail[:0], src...)
}

// valid reports whether the whole text is in the encoding.
func (c *check) valid() bool {
	c.decode(c.tail, true)
	return !c.invalid && len(c.tail) == 0
}
