package office

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestEntryReader_FailsOnAReadErrorThatWrapsTheEnd checks that a read that
// fails with an error wrapping io.EOF makes the entry malformed, and does not
// pass for its end.
func TestEntryReader_FailsOnAReadErrorThatWrapsTheEnd(t *testing.T) {
	r := newEntryReader(context.Background(), io.NopCloser(brokenReader{bytes.NewReader([]byte("half"))}), "content.xml")
	if data, err := io.ReadAll(r); !errors.Is(err, ErrMalformed) {
		t.Errorf("%q read with error %v, want %v", data, err, ErrMalformed)
	}
}

// TestOpenEntry_RefusesADeclaredSizeBeforeInflating checks that an entry
// whose header declares more than its room is refused when it is opened, by
// the limit that raises it.
func TestOpenEntry_RefusesADeclaredSizeBeforeInflating(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("content.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(make([]byte, 2<<20)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	if _, err := OpenEntry(ctx, zr.File[0], "content.xml"); limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("error %v, want one naming MaxConvertMemoryBytes", err)
	}
}
