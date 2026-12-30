package lexer

import (
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ioat"
)

// failingReader reads data and fails with err past its end.
type failingReader struct {
	data string
	err  error
}

func (f failingReader) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(f.data)) {
		return 0, f.err
	}
	return copy(p, f.data[off:]), nil
}

// TestNextTokenTellsAFailedReadFromTheEnd asserts that a failed read whose
// error wraps io.EOF is no end of the data, in the escape of a name as
// elsewhere: taken for the end, it cut the name short without an error.
func TestNextTokenTellsAFailedReadFromTheEnd(t *testing.T) {
	t.Parallel()

	failure := fmt.Errorf("connection closed: %w", io.ErrUnexpectedEOF)
	wrapsEOF := fmt.Errorf("connection closed: %w", io.EOF)
	for _, src := range []string{"/Na", "/Na#", "/Na#4", "(ab", "(ab\\", "<", "<41", "12", "key"} {
		for _, want := range []error{failure, wrapsEOF} {
			lex := NewLexer(ioat.NewReader(failingReader{src, want}, 1<<20, 0))
			if tok, err := lex.NextToken(); !errors.Is(err, want) || tok.Type != TokenError {
				t.Errorf("%q failing with %q: NextToken = %v, %v; want the read's error", src, want, tok, err)
			}
		}
	}
}
