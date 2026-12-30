package content

import (
	"bytes"
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
)

// TerminatedEnd returns how much of a content stream content written after it
// can follow and still be read as operators: all of it, unless the stream ends
// inside a literal or hex string that never terminates, in which case it is
// the end of the last operator, or 0 when none precedes it. Such a string runs
// to the end of the content (ISO 32000-1, 7.3.4.2 and 7.3.4.3), and a page's
// /Contents streams are read as one (7.8.2), so whatever a writer appends after
// the last byte, an EMC, a restoring Q or a stamp, is read as string bytes, not
// as operators. Viewers discard the unterminated token at the end of the
// content.
//
// With such a string, the operators are those [ParseStreamData] reads. In a
// stream it reads to the end, the bytes past the last one paint nothing, so
// content cut there renders as the whole did. It reads no operator past a stray
// "]" ([endsReading]), so the cut then falls before the "]", and none in a
// stream veraPDF gives up on ([gaveUp]), for which the result is 0. A stream it
// fails to parse, ctx ending the parse included, is left whole.
//
// # Corpus evidence
//
//   - pdfjs poppler-90-0-fuzzed.pdf: page 2 opens a literal string 2 KB into
//     its 22 KB stream that nothing closes, and the /Artifact sequence
//     remediation wrapped the page in stayed open, so veraPDF reported ISO
//     14289-1, 7.1 t3 and ISO 14289-2, 8.2.2 t1 on the remediated output.
//   - litho/pdf danglingstr_ua1.pdf: the stamp the mutate-stamp cell appends was
//     read inside the page's unterminated string, so qpdf reported the stamped
//     page as not carrying it.
func TerminatedEnd(ctx context.Context, data []byte) int {
	// Every token of a stream that terminates ends before the stream does, so
	// the parse below, which costs more than the scan, is for the rare stream
	// that does not.
	if tokensTerminate(data) {
		return len(data)
	}
	_, ranges, err := ParseStreamDataWithOffsets(ctx, data)
	if err != nil {
		return len(data)
	}
	// With no operator read, nothing is kept.
	last := 0
	if len(ranges) > 0 {
		last = ranges[len(ranges)-1].End
	}
	if last < 0 || last > len(data) || tokensTerminate(data[last:]) {
		return len(data)
	}
	return last
}

// tokensTerminate reports whether every token in b ends before b does, that
// is, whether b holds no string the lexer refuses: one b ends inside, or one too
// long for it. Each token consumes at least one byte, so the loop ends.
func tokensTerminate(b []byte) bool {
	// The lexer refuses only a token that starts with a "(" or a "<", so no
	// token past the last of either is read.
	last := max(bytes.LastIndexByte(b, '('), bytes.LastIndexByte(b, '<'))
	r := ioat.NewBytesReader(b, 0)
	// The tokens are dropped: interning spares a copy of each repeated one.
	lex := lexer.NewLexer(r).WithVeraPDFTokens().WithInterning()
	for r.Position() <= int64(last) {
		tok, err := lex.NextToken()
		if tok.Type == lexer.TokenError {
			return false
		}
		if tok.Type == lexer.TokenEOF || err != nil {
			break
		}
	}
	return true
}
