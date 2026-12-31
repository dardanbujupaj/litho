package typeset_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// counted counts the bytes read from r.
type counted struct {
	r io.Reader
	n *int64
}

func (c counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	*c.n += int64(n)
	return n, err
}

// TestWrite_ReadsAFileUpToItsSize checks a file that holds more than it says
// is refused after one byte too many, not read to its end, and one that
// changed between its two reads, a file compression does not make smaller,
// is refused too.
func TestWrite_ReadsAFileUpToItsSize(t *testing.T) {
	t.Parallel()
	noise := make([]byte, 1<<20)
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: a fixture
	for i := range noise {
		noise[i] = byte(r.Uint32())
	}
	// Too short to be probed and no smaller compressed, so read twice.
	twice := noise[:20<<10]
	for _, tc := range []struct {
		scenario      string
		size          int64
		first, second []byte
	}{
		{"longer", 10, noise, noise},
		{"longer, read twice", int64(len(twice)) - 100, twice, twice},
		{"shorter the second time", int64(len(twice)), twice, twice[:len(twice)-1]},
	} {
		var read int64
		opens := 0
		f := typeset.File{Name: "a", Size: tc.size, Open: func(context.Context) (io.Reader, error) {
			read = 0
			opens++
			if opens == 1 {
				return counted{bytes.NewReader(tc.first), &read}, nil
			}
			return counted{bytes.NewReader(tc.second), &read}, nil
		}}
		doc := &typeset.Document{Pages: []*typeset.Page{{Width: 100, Height: 100}}, Files: []typeset.File{f}}
		err := typeset.Write(context.Background(), doc, io.Discard, typeset.Options{})
		if !errors.Is(err, typeset.ErrInvalidFile) {
			t.Errorf("%s: %v after %d opens, want ErrInvalidFile", tc.scenario, err, opens)
		}
		if read > tc.size+1 {
			t.Errorf("%s: %d bytes read of a file of %d", tc.scenario, read, tc.size)
		}
	}
}
