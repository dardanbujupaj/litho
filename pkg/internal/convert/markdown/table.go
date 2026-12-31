package markdown

import (
	"bytes"

	"github.com/gomarkdown/markdown/ast"
)

// cutRows counts the rows of the tables of a document that hold text past the
// last column. The parser drops it without a word, as GitHub does (GFM 0.29,
// 4.10: the excess is ignored).
type cutRows int

// block adds the rows of the table data starts with, if it does. It is a
// parser.BlockFunc, called at the start of each block, that parses none.
func (c *cutRows) block(data []byte) (ast.Node, []byte, int) {
	line, rest := cutLine(data)
	if bytes.IndexByte(line, '|') < 0 || startsOther(line) {
		return nil, nil, 0
	}
	columns := delimiters(line)
	if columns == 0 {
		header := line
		line, rest = cutLine(rest)
		if columns = delimiters(line); columns != headerColumns(header) {
			return nil, nil, 0
		}
	}
	for len(rest) > 0 {
		if line, rest = cutLine(rest); bytes.IndexByte(line, '|') < 0 {
			break // the line after the table
		}
		if pastColumns(line, columns) {
			*c++
		}
	}
	return nil, nil, 0
}

// cutLine returns the first line of data without its end, and what follows it.
func cutLine(data []byte) (line, rest []byte) {
	line, rest, _ = bytes.Cut(data, []byte{'\n'})
	return line, rest
}

// startsOther reports whether line starts a block the parser looks for before
// a table: a heading, HTML, a quote, indented or fenced code.
func startsOther(line []byte) bool {
	for _, mark := range []string{"#", "<", ">", "    ", "\t", "```", "~~~"} {
		if bytes.HasPrefix(line, []byte(mark)) {
			return true
		}
	}
	return false
}

// delimiters returns the columns the delimiter row line sets, 0 for a line that
// is none.
func delimiters(line []byte) int {
	if len(bytes.Trim(line, "|:- ")) > 0 || bytes.IndexByte(line, '-') < 0 {
		return 0
	}
	cells := bytes.TrimSpace(line)
	if cells[0] == '|' && line[0] != '|' {
		return 0 // the parser takes no indented pipe here
	}
	return bytes.Count(bytes.Trim(cells, "|"), []byte{'|'}) + 1
}

// headerColumns returns the columns of the table header line.
func headerColumns(line []byte) int {
	n := 1
	for i := nextPipe(line, 0); i < len(line); i = nextPipe(line, i+1) {
		if i > 0 && len(bytes.TrimSpace(line[i+1:])) > 0 {
			n++
		}
	}
	return n
}

// nextPipe returns the index of the first pipe of line from i on that ends a
// cell, the length of line when none does: a pipe after a backslash or in a
// code span does not.
func nextPipe(line []byte, i int) int {
	for ; i < len(line); i++ {
		switch line[i] {
		case '|':
			return i
		case '\\':
			i++
		case '`':
			end := pastRun(line, i)
			if n := bytes.Index(line[end:], line[i:end]); n >= 0 {
				i = end + n + end - i
			} else {
				i = end
			}
			i--
		}
	}
	return len(line)
}

// pastRun returns the index past the run of the byte at i.
func pastRun(line []byte, i int) int {
	b := line[i]
	for i < len(line) && line[i] == b {
		i++
	}
	return i
}

// pastColumns reports whether the table row line holds text past its first
// columns cells. Pipes in a row end one cell, which spans as many columns.
func pastColumns(line []byte, columns int) bool {
	i := 0
	if line[0] == '|' {
		i = pastRun(line, 0)
	}
	for range columns {
		if i = nextPipe(line, i); i == len(line) {
			return false
		}
		i = pastRun(line, i)
	}
	return len(bytes.Trim(line[i:], "| \t\r")) > 0
}
