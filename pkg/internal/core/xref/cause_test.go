package xref

import (
	"bytes"
	"compress/zlib"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestParseXRef_KeepsTheCause asserts that a malformed section keeps the error
// behind it: a caller tells from it a limit, which a field raises, from damage.
func TestParseXRef_KeepsTheCause(t *testing.T) {
	t.Parallel()

	const past = "99999999999999999999"
	for _, table := range []string{
		"xref\n" + past + " 1\n",
		"xref\n0 " + past + "\n",
		"xref\n0 1\n" + past + " 0 n\n",
		"xref\n0 1\n0 " + past + " n\n",
	} {
		lex := lexer.NewLexer(ioat.NewReader(strings.NewReader(table), int64(len(table)), 0))
		_, _, _, err := ParseXRefTable(t.Context(), lex, map[int]XRefEntry{}, 0)
		if !errors.Is(err, ErrMalformedXRef) || !errors.Is(err, strconv.ErrRange) {
			t.Errorf("%q: %v, want ErrMalformedXRef and strconv.ErrRange", table, err)
		}
	}

	var data bytes.Buffer
	z := zlib.NewWriter(&data)
	if _, err := z.Write(make([]byte, 3000)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	stream := ast.NewStream(ast.PdfDict{
		"W":      ast.PdfArray{ast.PdfInt(1), ast.PdfInt(1), ast.PdfInt(1)},
		"Size":   ast.PdfInt(1000),
		"Filter": ast.PdfName("FlateDecode"),
	}, data.Bytes())
	_, err := ParseXRefStream(t.Context(), stream, map[int]XRefEntry{}, filter.NewDecoder(nil, models.Limits{MaxStreamBytes: 1000}))
	if !errors.Is(err, ErrMalformedXRef) || limits.Field(err) != "MaxStreamBytes" {
		t.Errorf("a stream past the limit: %v, want ErrMalformedXRef naming MaxStreamBytes", err)
	}
}
