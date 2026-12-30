package parser

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
)

// TestScanFindsEndstreamAcrossFills asserts that the scan for the end of a
// stream with no usable /Length finds the keyword wherever the fills of the
// reader cut it, and reads on from there.
func TestScanFindsEndstreamAcrossFills(t *testing.T) {
	head := "1 0 obj << >> stream\n"
	// The fills grow from 512 bytes to 32 KB: 512, 1024, 2048 and so on.
	for _, end := range []int{512, 1536, 65024} {
		for cut := -1; cut <= len("endstream")+1; cut++ {
			body := bytes.Repeat([]byte("the endst "), end/10+1)[:end-len(head)-cut]
			data := append(append([]byte(head), body...), "endstream endobj 7"...)
			for name, r := range map[string]*ioat.Reader{
				"file":   ioat.NewReader(bytes.NewReader(data), int64(len(data)), 0),
				"memory": ioat.NewBytesReader(data, 0),
			} {
				p := NewParser(lexer.NewLexer(r))
				obj, err := p.ParseObject(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				got, err := obj.(ast.PdfStream).Bytes(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, body) {
					t.Errorf("%s, keyword %d bytes before %d: read %d bytes, want %d", name, cut, end, len(got), len(body))
				}
				if next, err := p.ParseObject(t.Context()); err != nil || next != ast.PdfInt(7) {
					t.Errorf("%s, keyword %d bytes before %d: next object %v, %v; want 7", name, cut, end, next, err)
				}
			}
		}
	}
}

// TestScanStopsOnReadError asserts that the scan returns the error of the
// underlying reader rather than a stream cut where the read failed.
func TestScanStopsOnReadError(t *testing.T) {
	failure := errors.New("disk gone")
	data := append([]byte("1 0 obj << >> stream\n"), bytes.Repeat([]byte("x"), 4096)...)
	r := ioat.NewReader(failAfter{data[:600], failure}, int64(len(data)), 0)
	if obj, err := NewParser(lexer.NewLexer(r)).ParseObject(t.Context()); !errors.Is(err, failure) {
		t.Errorf("ParseObject = %v, %v; want the read's error", obj, err)
	}
}

// failAfter reads data and fails with err past its end.
type failAfter struct {
	data []byte
	err  error
}

func (f failAfter) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(f.data)) {
		return 0, f.err
	}
	n := copy(p, f.data[off:])
	if n < len(p) {
		return n, f.err
	}
	return n, nil
}

// TestScanFindsEndstreamAfterItsOwnStart asserts that data ending in the first
// bytes of the keyword does not hide the keyword after it: read past, the
// stream took the rest of the file as data.
func TestScanFindsEndstreamAfterItsOwnStart(t *testing.T) {
	for n := 1; n <= len("endstrea"); n++ {
		for _, repeat := range []int{1, 2} {
			body := strings.Repeat("endstream"[:n], repeat)
			obj := parseOne(t, "1 0 obj << >> stream\n"+body+"endstream endobj 2 0 obj << >> stream\nX\nendstream endobj")
			got, err := obj.(ast.PdfStream).Bytes(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != body {
				t.Errorf("data %q reads as %q", body, got)
			}
		}
	}
}
