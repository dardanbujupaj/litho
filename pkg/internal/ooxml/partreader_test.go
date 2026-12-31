package ooxml

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/iotest"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestPartReader_NamesAReadErrorThatWrapsTheEnd checks that a read that
// fails with an error wrapping io.EOF is an error of the part, and does not
// pass for its end.
func TestPartReader_NamesAReadErrorThatWrapsTheEnd(t *testing.T) {
	cut := fmt.Errorf("the disk was removed: %w", io.EOF)
	r := &partReader{ctx: context.Background(), rc: io.NopCloser(iotest.ErrReader(cut)), p: &Package{}, name: "word/document.xml", limit: 1}
	if _, err := r.Read(make([]byte, 1)); !errors.Is(err, office.ErrMalformed) || !errors.Is(err, cut) {
		t.Errorf("error %v, want office.ErrMalformed over %v", err, cut)
	}
}
