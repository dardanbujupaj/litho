package office

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
)

// brokenReader returns the bytes of r, then an error that wraps io.EOF.
type brokenReader struct{ r io.Reader }

func (b brokenReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil {
		err = fmt.Errorf("the connection was cut: %w", err)
	}
	return n, err
}

// TestHold_FailsOnAReadErrorThatWrapsTheEnd checks that a read that fails
// with an error wrapping io.EOF fails, and does not pass for the end of the
// data.
func TestHold_FailsOnAReadErrorThatWrapsTheEnd(t *testing.T) {
	data, _, err := Hold(context.Background(), nil, brokenReader{bytes.NewReader([]byte("half"))}, "a part", 8, 8)
	if err == nil {
		t.Errorf("%q read whole from a reader that failed", data)
	}
}

// TestReadSource_NamesAReadErrorThatWrapsTheEnd checks that such an error,
// met while the source goes to its temp file, is one of the source.
func TestReadSource_NamesAReadErrorThatWrapsTheEnd(t *testing.T) {
	src := brokenReader{bytes.NewReader(make([]byte, 100))}
	if _, err := ReadSource(context.Background(), src, SourceOptions{Hold: 10}); !errors.Is(err, errSourceRead) {
		t.Errorf("error %v, want one of reading the source", err)
	}
}
