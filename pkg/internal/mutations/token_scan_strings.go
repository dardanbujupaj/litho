package mutations

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// maxStringPiece is how many bytes [stringWriter] gathers before it reads them.
const maxStringPiece = 64 << 10

// writtenStrings calls visit with every string written in runs, pieces of the
// decoded data of one content stream: the operands of its operators, those of its
// arrays and those of its property lists. array numbers the array a string is an
// element of, from 1, and is 0 outside one. It reads the strings and the brackets
// around them, and no operator, so it finds the strings of a stream a content
// parser gives up on or reads only the start of: an array or a string left open,
// an operator inside an array, a stray bracket. An empty string is left out.
//
// A string is read as every reader does (ISO 32000-1, 7.3.4), a hexadecimal one
// past the characters that are no digit. What such a character may have run
// into the string is read on its own as well, and so is what follows a literal
// string nothing closes, which takes the rest of the data: from there on, each
// parenthesis begins a string that the next one ends.
//
// The work is linear in the data. A few bytes can write a string that takes
// many times their number once read, so no more than a piece of them is held at
// once.
func writtenStrings(ctx context.Context, runs [][]byte, visit func(s ast.PdfString, array int)) error {
	w := stringWriter{ctx: ctx, visit: visit}
	for _, run := range runs {
		w.read(run)
	}
	w.flush()
	return w.err
}

// stringWriter gathers the strings [writtenStrings] finds as the elements of an
// array a content parser reads.
type stringWriter struct {
	ctx   context.Context
	visit func(s ast.PdfString, array int)
	out   []byte
	// arrays holds the number of the array each string of out is an element of.
	arrays []int
	// array is the number of the last array begun.
	array int
	// inArray is set between a "[" and the "]" that closes it.
	inArray bool
	err     error
}

func (w *stringWriter) read(data []byte) {
	// open is set past a literal string nothing closes.
	open := false
	// hexEnd is where the last hexadecimal string that holds a character that
	// is no digit ends. The strings before it are read aside.
	hexEnd := 0
	for i := 0; i < len(data) && w.err == nil; i++ {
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
				w.array++
				w.inArray = true
			}
		case ']':
			if !aside {
				w.inArray = false
			}
		case '(':
			if !open && !aside {
				if n := literalLength(data[i:]); n > 0 {
					w.show(false, '(', data[i+1:i+n-1], ')')
					i += n - 1
					continue
				}
				open = true
			}
			w.show(aside, '(', data[i+1:i+1+openLength(data[i+1:])], ')')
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
				w.show(true, '<', digits, '>')
				hexEnd = len(data)
				if n := bytes.IndexByte(data[end:], '>'); n >= 0 {
					hexEnd = end + n
				}
				digits = hexDigits(data[i+1 : hexEnd])
			}
			w.show(aside, '<', digits, '>')
			i = end - 1
		}
	}
}

// show adds the string text spells between its delimiters. One read aside is no
// element of the array around it.
func (w *stringWriter) show(aside bool, left byte, text []byte, right byte) {
	if len(text) == 0 {
		return
	}
	array := 0
	if w.inArray && !aside {
		array = w.array
	}
	w.arrays = append(w.arrays, array)
	w.out = append(append(append(w.out, left), text...), right)
	if len(w.out) >= maxStringPiece {
		w.flush()
	}
}

// flush reads the strings gathered.
func (w *stringWriter) flush() {
	if w.err != nil || len(w.arrays) == 0 {
		return
	}
	ops, err := content.ParseStreamData(w.ctx, slices.Concat([]byte("["), w.out, []byte("]TJ")))
	if err != nil {
		w.err = err
		return
	}
	var strs ast.PdfArray
	if len(ops) == 1 && len(ops[0].Operands) == 1 {
		strs, _ = ops[0].Operands[0].(ast.PdfArray)
	}
	if len(strs) != len(w.arrays) {
		w.err = fmt.Errorf("%d strings read as %d", len(w.arrays), len(strs))
		return
	}
	for i, item := range strs {
		if s, isStr := item.(ast.PdfString); isStr {
			w.visit(s, w.arrays[i])
		}
	}
	w.out, w.arrays = w.out[:0], w.arrays[:0]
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
