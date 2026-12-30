package typeset_test

import (
	"bytes"
	"compress/zlib"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// FuzzAlphaRows reads arbitrary bytes as the alpha of a picture: it fails
// with a sentinel or hands every row at its width.
func FuzzAlphaRows(f *testing.F) {
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	_, _ = z.Write(bytes.Repeat([]byte{0, 128, 255}, 12)) // a bytes.Buffer takes every write
	_ = z.Close()                                         // likewise
	f.Add(b.Bytes(), uint8(6), uint8(6))
	f.Add(b.Bytes()[:b.Len()/2], uint8(6), uint8(6))
	f.Fuzz(func(t *testing.T, data []byte, w, h uint8) {
		src := &typeset.ImageSource{Width: int(w) + 1, Height: int(h) + 1, Alpha: data}
		rows := 0
		found, err := src.AlphaRows(t.Context(), func(y int, row []byte) {
			if y != rows || len(row) != src.Width {
				t.Fatalf("row %d of %d pixels, want row %d of %d", y, len(row), rows, src.Width)
			}
			rows++
		})
		switch {
		case err != nil:
			if !errors.Is(err, typeset.ErrInvalidImage) {
				t.Fatalf("unwrapped error %v", err)
			}
		case found && rows != src.Height:
			t.Fatalf("%d rows, want %d", rows, src.Height)
		}
	})
}
