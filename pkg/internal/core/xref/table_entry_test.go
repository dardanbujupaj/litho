package xref

import (
	"bytes"
	"fmt"
	"maps"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
)

// tableOf returns a table of n entries, each written with format, and its
// trailer.
func tableOf(n int, format string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "xref\n0 %d\n", n)
	fmt.Fprintf(&b, format, 0, 65535, "f")
	for i := 1; i < n; i++ {
		fmt.Fprintf(&b, format, 15+120*i, i%3, "n")
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d >>\n", n)
	return b.Bytes()
}

// TestTableEntriesReadTheSameHoweverWritten asserts that an entry gives the
// same object with the digits and the end-of-line markers ISO 32000-1, 7.5.4
// states as with the ones producers write in their place, past the size of the
// reader's buffer too.
func TestTableEntriesReadTheSameHoweverWritten(t *testing.T) {
	const n = 3000
	want := make(map[int]XRefEntry, n)
	want[0] = XRefEntry{Generation: 65535, Free: true, Type: XRefTypeFree}
	for i := 1; i < n; i++ {
		want[i] = XRefEntry{Offset: int64(15 + 120*i), Generation: i % 3, Type: XRefTypeNormal}
	}
	for _, format := range []string{
		"%010d %05d %s \n",
		"%010d %05d %s \r",
		"%010d %05d %s\r\n",
		"%010d %05d %s\n",
		"%010d %05d %s%%c\n",
		"%d %d %s\n",
		"%010d\t%05d\t%s\n",
		"\n %011d  %06d  %s",
	} {
		data := tableOf(n, format)
		if format[len(format)-1] == 's' {
			data = bytes.Replace(data, []byte("trailer"), []byte("\ntrailer"), 1)
		}
		for name, r := range map[string]*ioat.Reader{
			"file":   ioat.NewReader(bytes.NewReader(data), int64(len(data)), 0),
			"memory": ioat.NewBytesReader(data, 0),
		} {
			got := make(map[int]XRefEntry)
			if _, _, _, err := ParseXRefTable(t.Context(), lexer.NewLexer(r), got, 1<<20); err != nil {
				t.Errorf("%s, entries %q: %v", name, format, err)
				continue
			}
			if !maps.Equal(got, want) {
				t.Errorf("%s, entries %q: the entries differ", name, format)
			}
		}
	}
}

// benchEntries is the number of objects of a large file.
const benchEntries = 100000

// BenchmarkParseXRefTable reads the table of a large file.
func BenchmarkParseXRefTable(b *testing.B) {
	data := tableOf(benchEntries, "%010d %05d %s \n")
	src := bytes.NewReader(data)
	b.ReportAllocs()
	for b.Loop() {
		lex := lexer.NewLexer(ioat.NewReader(src, int64(len(data)), 0))
		if _, _, _, err := ParseXRefTable(b.Context(), lex, make(map[int]XRefEntry), 1<<20); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkParseXRefStream reads the cross-reference stream of a large file.
func BenchmarkParseXRefStream(b *testing.B) {
	data := make([]byte, 0, 7*benchEntries)
	for i := range benchEntries {
		off := 15 + 120*i
		data = append(data, 1, byte(off>>24), byte(off>>16), byte(off>>8), byte(off), 0, 0)
	}
	stream := ast.NewStream(ast.PdfDict{
		"W":    ast.PdfArray{ast.PdfInt(1), ast.PdfInt(4), ast.PdfInt(2)},
		"Size": ast.PdfInt(benchEntries),
	}, data)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ParseXRefStream(b.Context(), stream, make(map[int]XRefEntry), nil); err != nil {
			b.Fatal(err)
		}
	}
}
