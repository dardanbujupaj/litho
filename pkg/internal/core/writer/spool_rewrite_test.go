package writer

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestSpoolRewritesAStreamOfAnotherSpool locks that a stream whose bytes
// another spool holds is written at the end of the spool's own file, without
// a wait for the lock the call itself holds.
func TestSpoolRewritesAStreamOfAnotherSpool(t *testing.T) {
	t.Parallel()
	other, own := NewSpool(t.TempDir()), NewSpool(t.TempDir())
	defer other.Close()
	defer own.Close()
	old, err := other.Stream(ast.PdfDict{"K": ast.PdfInt(1)}, []byte("the old bytes"))
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		s   ast.PdfStream
		err error
	}
	done := make(chan result, 1)
	go func() {
		s, err := own.Rewrite(old, []byte("new"))
		done <- result{s, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		got, err := r.s.Bytes(context.Background())
		if err != nil || !bytes.Equal(got, []byte("new")) || r.s.Dict["K"] != ast.PdfInt(1) || own.Size() != 3 {
			t.Errorf("%q, %v, dictionary %v, %d bytes in the file", got, err, r.s.Dict, own.Size())
		}
		if was, err := old.Bytes(context.Background()); err != nil || string(was) != "the old bytes" {
			t.Errorf("the other spool's stream reads %q, %v", was, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Rewrite never returned")
	}
}
