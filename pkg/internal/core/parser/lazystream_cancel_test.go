package parser

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
)

// A stream first read under a cancelled context stays readable: the
// cancellation belongs to the call, not to the file.
func TestLazyStreamKeepsNoCancellation(t *testing.T) {
	data := []byte("1 0 obj << /Length 5 >> stream\nhello\nendstream endobj")
	obj, err := NewParser(lexer.NewLexer(ioat.NewBytesReader(data, 0))).ParseObject(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stream := obj.(ast.PdfStream)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for name, load := range map[string]func(context.Context) ([]byte, error){"Bytes": stream.Bytes, "UnkeptLoader": stream.UnkeptLoader()} {
		if _, err := load(cancelled); !errors.Is(err, context.Canceled) {
			t.Errorf("%s under a cancelled context: %v, want context.Canceled", name, err)
		}
	}
	if stream.Kept() {
		t.Error("the cancelled calls kept something")
	}
	if got, err := stream.Bytes(t.Context()); err != nil || string(got) != "hello" {
		t.Errorf("Bytes after a cancelled call = %q, %v; want \"hello\"", got, err)
	}
	if got, err := stream.Bytes(cancelled); err != nil || string(got) != "hello" {
		t.Errorf("Bytes of a kept stream under a cancelled context = %q, %v; want \"hello\"", got, err)
	}
}
