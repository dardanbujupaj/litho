package parser

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
)

// cutShortSources are objects read up to the X, inside a value.
var cutShortSources = map[string]string{
	"dictionary":          "<< /A 1 /B X",
	"nested dictionary":   "<< /A 1 /B << /C 2 /D X",
	"array":               "[1 2 X",
	"array in dictionary": "<< /A 1 /B [2 X",
	"indirect object":     "1 0 obj X",
}

// TestParseObjectFailsOnAFailedRead asserts that an object whose read fails
// part way fails with the read's error: returned with the entries before it,
// or as null, it read as whole.
func TestParseObjectFailsOnAFailedRead(t *testing.T) {
	t.Parallel()

	failure := errors.New("disk gone")
	for name, src := range cutShortSources {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := []byte(src[:len(src)-1])
			p := NewParser(lexer.NewLexer(ioat.NewReader(failAfter{data, failure}, 1<<20, 0)))
			if obj, err := p.ParseObject(t.Context()); !errors.Is(err, failure) {
				t.Errorf("ParseObject = %v, %v; want the read's error", obj, err)
			}
		})
	}
}

// TestParseObjectFailsOnceContextEnds asserts that an object ctx ends inside
// of fails with ctx's error rather than keeping the entries before the end.
func TestParseObjectFailsOnceContextEnds(t *testing.T) {
	t.Parallel()

	for name, src := range cutShortSources {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			data := []byte(src[:len(src)-1] + "[3 4] >> ] >>")
			p := NewParser(lexer.NewLexer(ioat.NewReader(cancelAt{data, len(src) - 1, cancel}, int64(len(data)), 0)))
			if obj, err := p.ParseObject(ctx); !errors.Is(err, context.Canceled) {
				t.Errorf("ParseObject = %v, %v; want context.Canceled", obj, err)
			}
		})
	}
}

// cancelAt reads data up to end, and cancels at the first read from there.
type cancelAt struct {
	data   []byte
	end    int
	cancel context.CancelFunc
}

func (c cancelAt) ReadAt(p []byte, off int64) (int, error) {
	if off < int64(c.end) {
		p = p[:min(len(p), c.end-int(off))]
	} else {
		c.cancel()
	}
	return copy(p, c.data[off:]), nil
}
