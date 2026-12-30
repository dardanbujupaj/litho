package rtf

import (
	"bufio"
	"io"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// Signature starts every RTF source (RTF 1.9.1, Contents of an RTF File).
const Signature = `{\rtf`

// Kind is the kind of a [Token].
type Kind uint8

// The kinds of a token.
const (
	// Data is text, in the code page of the current font: a run of bytes,
	// or the byte of one \'hh.
	Data Kind = iota
	// Open and Close start and end a group.
	Open
	Close
	// Word is a control word, Symbol a control symbol other than \'hh.
	Word
	Symbol
	// Binary is the data after a \bin.
	Binary
)

// Token is one piece of an RTF source.
type Token struct {
	Kind Kind
	// Word is the name of a control word.
	Word string
	// Symbol is the character of a control symbol.
	Symbol byte
	// Number reports that a control word carries a parameter, Value, 0
	// without one.
	Number bool
	Value  int
	// Bytes is the text of a Data token, valid until the next token.
	Bytes []byte
	// At is where the token starts in the source, and Len how many bytes
	// of data a Binary token has there.
	At, Len int64
}

// lexerBuffer is how much of the source a [Lexer] holds, and so the most
// text one token carries.
const lexerBuffer = 32 << 10

// maxWord caps the letters of a control word (RTF 1.9.1, Conventions of an
// RTF Reader: 32 letters); those past it start text, as Word reads them.
const maxWord = 32

// maxDigits caps the digits of a control word's number; those past it start
// text. A number holds ten (RTF 1.9.1, Conventions of an RTF Reader), and
// some writers give a picture's \bliptag thirteen, none of them its data.
const maxDigits = 32

// Lexer cuts an RTF source into tokens. It never fails on the source's
// content: what is no control word is text, and a source cut short ends.
//
// A Lexer is not safe for concurrent use.
type Lexer struct {
	r     *bufio.Reader
	at    int64
	words map[string]string
	hex   [1]byte
}

// NewLexer returns a Lexer of the source r reads.
func NewLexer(r io.Reader) *Lexer {
	return &Lexer{r: bufio.NewReaderSize(r, lexerBuffer), words: map[string]string{}}
}

// Next returns the next token, false at the source's end. It fails with the
// error of the source's reader alone.
func (l *Lexer) Next() (Token, bool, error) {
	for {
		b, err := l.peek()
		if err != nil {
			return Token{}, false, err
		}
		if len(b) == 0 {
			return Token{}, false, nil
		}
		t := Token{At: l.at}
		switch b[0] {
		case '\r', '\n', 0:
			l.skip(1)
			continue
		case '{':
			t.Kind = Open
			l.skip(1)
			return t, true, nil
		case '}':
			t.Kind = Close
			l.skip(1)
			return t, true, nil
		case '\\':
			ok, err := l.control(&t)
			return t, ok, err
		}
		n := 1
		for n < len(b) && b[n] != '{' && b[n] != '}' && b[n] != '\\' && b[n] != '\r' && b[n] != '\n' && b[n] != 0 {
			n++
		}
		t.Bytes = b[:n]
		l.skip(n)
		return t, true, nil
	}
}

// Offset returns where in the source the token after the last one read
// starts, or white space before it.
func (l *Lexer) Offset() int64 { return l.at }

// peek returns the bytes held, at least one unless the source has ended.
func (l *Lexer) peek() ([]byte, error) {
	if _, err := l.r.Peek(1); err != nil {
		if err == io.EOF { // a failed read may wrap it
			return nil, nil
		}
		return nil, err
	}
	return l.r.Peek(l.r.Buffered())
}

// skip drops n bytes that are held.
func (l *Lexer) skip(n int) {
	n, _ = l.r.Discard(n) // held bytes discard without reading
	l.at += int64(n)
}

// control reads the control word or symbol at a backslash into t, false at
// the source's end.
func (l *Lexer) control(t *Token) (bool, error) {
	// A word, its number and the space after it.
	b, err := l.r.Peek(maxWord + maxDigits + 3)
	if err != nil && err != io.EOF { // a failed read may wrap it
		return false, err
	}
	if len(b) < 2 {
		l.skip(len(b))
		return false, nil
	}
	b = b[1:]
	if c := b[0]; !letter(c) {
		if c != '\'' {
			t.Kind, t.Symbol = Symbol, c
			l.skip(2)
			return true, nil
		}
		if len(b) < 3 {
			l.skip(1 + len(b))
			return false, nil
		}
		hi, lo := hexDigit(b[1]), hexDigit(b[2])
		l.skip(4)
		if hi < 0 || lo < 0 {
			return true, nil // a Data token without bytes
		}
		l.hex[0] = hexByte(hi, lo)
		t.Bytes = l.hex[:]
		return true, nil
	}
	n := 1
	for n < len(b) && n < maxWord && letter(b[n]) {
		n++
	}
	t.Kind = Word
	word, ok := l.words[string(b[:n])]
	if !ok {
		word = string(b[:n])
		if len(l.words) < maxWordsKept {
			l.words[word] = word
		}
	}
	t.Word = word
	end := n
	if end < len(b) && b[end] == '-' {
		end++
	}
	digits := end
	for end < len(b) && end <= n+maxDigits && b[end] >= '0' && b[end] <= '9' {
		end++
	}
	if end == digits {
		end = n // a hyphen after a word is text
	} else if v, err := intconv.Atoi32(string(b[n:end])); err == nil {
		t.Number, t.Value = true, v
	}
	if end < len(b) && b[end] == ' ' {
		end++
	}
	l.skip(1 + end)
	if word == "bin" && t.Number {
		t.Kind, t.At = Binary, l.at
		skipped, err := io.CopyN(io.Discard, l.r, int64(max(t.Value, 0)))
		l.at += skipped
		t.Len = skipped
		if err != nil && err != io.EOF { // a failed read may wrap it
			return false, err
		}
	}
	return true, nil
}

// maxWordsKept caps the control words whose strings a [Lexer] shares. Not a
// limit on the source: a word past it is a string of its own. The
// specification defines about 1,800.
const maxWordsKept = 4096

func letter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// hexDigit returns the value of a hexadecimal digit, -1 for another
// character.
func hexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return -1
}

func hexByte(hi, lo int) byte { return byte((hi<<4 | lo) & 0xFF) }

// DataReader reads the data a picture or an object writes from start to end
// of the source at: hexadecimal digits, two a byte, other characters passed
// over.
func DataReader(at io.ReaderAt, start, end int64) io.Reader {
	return &dataReader{r: bufio.NewReader(io.NewSectionReader(at, start, end-start))}
}

type dataReader struct{ r *bufio.Reader }

func (d *dataReader) Read(p []byte) (int, error) {
	for n := range p {
		hi := -1
		for {
			c, err := d.r.ReadByte()
			if err != nil {
				return n, err
			}
			v := hexDigit(c)
			if v < 0 {
				continue
			}
			if hi < 0 {
				hi = v
				continue
			}
			p[n] = hexByte(hi, v)
			break
		}
	}
	return len(p), nil
}
