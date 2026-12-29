package parser

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
)

// benchContent returns the operands and operators of a text page, repeated
// ones among them as a producer writes them.
func benchContent() []byte {
	var b strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&b, "BT /F1 12 Tf 1 0 0 1 %d.%02d 700 Tm [(Hello) -20 (world) 15.5 <0041>] TJ ET\n", i%600, i%100)
	}
	return []byte(b.String())
}

// BenchmarkContentOperands reads the objects of a content stream as the
// content package does, sharing the repeated ones. The operators fail as
// objects and are skipped.
func BenchmarkContentOperands(b *testing.B) {
	data := benchContent()
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		p := NewParser(lexer.NewLexer(ioat.NewBytesReader(data, 0)).WithInterning()).WithBoxedOperands()
		for {
			tok, err := p.Peek(0)
			if err != nil || tok.Type == lexer.TokenEOF {
				break
			}
			if tok.Type == lexer.TokenKeyword {
				if _, err := p.Consume(); err != nil {
					b.Fatal(err)
				}
				continue
			}
			if _, err := p.ParseObject(b.Context()); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// BenchmarkPageObject reads one page dictionary from a file, bounded by the
// next object and by a limit, as each object of a document is read.
func BenchmarkPageObject(b *testing.B) {
	data := []byte("7 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595.28 841.89] /Contents [10 0 R 11 0 R]\n" +
		"/Resources << /Font << /F1 4 0 R /F2 5 0 R >> /XObject << /Im1 12 0 R >> /ProcSet [/PDF /Text] >>\n" +
		"/Annots [20 0 R 21 0 R 22 0 R] /StructParents 300 /Title (A title) /ID <6162636465666768> >>\nendobj\n")
	src := bytes.NewReader(data)
	b.ReportAllocs()
	for b.Loop() {
		p := NewParser(lexer.NewLexer(ioat.NewReader(src, int64(len(data)), 0))).WithObjectLimit(1 << 20).WithObjectEnd(int64(len(data)))
		if _, err := p.ParseObject(b.Context()); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkStream reads a stream object of 1 MB of incompressible data, whose
// end a direct /Length states or, for an indirect one, a scan finds.
func BenchmarkStream(b *testing.B) {
	body := make([]byte, 1<<20)
	x := uint32(1)
	for i := range body {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		body[i] = byte(x)
	}
	for name, length := range map[string]string{"direct": fmt.Sprint(len(body)), "indirect": "8 0 R"} {
		b.Run(name, func(b *testing.B) {
			data := []byte("7 0 obj\n<< /Filter /FlateDecode /Length " + length + " >>\nstream\n")
			data = append(append(data, body...), "\nendstream\nendobj\n"...)
			var src io.ReaderAt = bytes.NewReader(data)
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				p := NewParser(lexer.NewLexer(ioat.NewReader(src, int64(len(data)), 0)))
				if _, err := p.ParseObject(b.Context()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
