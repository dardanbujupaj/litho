package document

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// stubLastTrailerPDF builds a damaged incremental update whose LAST trailer is
// a stub carrying only /Size and /ID, while the real trailer earlier in the
// file states /Info, /Root and /Prev. Both startxref offsets are unusable, so
// the reader falls back to a rebuild.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100982.pdf, thread_100_100983.pdf: the shape this
//     fixture reproduces. Their first startxref is a malformed 0 and their
//     second points into the file body rather than at an xref table.
func stubLastTrailerPDF() []byte {
	return []byte(
		"%PDF-1.4\n" +
			"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
			"2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n" +
			"3 0 obj\n<< /ModDate (D:20200101000000Z) /Creator (Acme) >>\nendobj\n" +
			"trailer<< /Size 4 /Info 3 0 R /Root 1 0 R /Prev 0 /ID [<aa> <aa>] >>\nstartxref\n0\n%%EOF\n" +
			"trailer<< /Size 4 /ID [<aa> <aa>] >>\nstartxref\n173\n%%EOF\n")
}

// noTrailerPDF has parseable objects but no trailer keyword at all, so the
// rebuild synthesizes one. Nothing may be recovered into a trailer litho
// invented.
func noTrailerPDF() []byte {
	return []byte(
		"%PDF-1.4\n" +
			"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
			"2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n" +
			"3 0 obj\n<< /ModDate (D:20200101000000Z) /Creator (Acme) >>\nendobj\n" +
			"startxref\n99999\n%%EOF\n")
}

// TestRebuild_RecoversInfoFromEarlierTrailer pins that a rebuild whose
// recovered trailer lacks /Info takes it from the newest earlier trailer that
// states one.
//
// The xref CHAIN path already carries /Root and /Info forward across sections
// with [mergeTrailerKeys]; the rebuild path did not, so a file whose last
// trailer is a stub lost an /Info it plainly declares. ISO 19005-4, 6.1.3 t4
// and t5 read that entry, so litho reported neither.
//
// Only /Info is recovered, and only when a real trailer was found. The
// synthesized arm is the guard that matters: litho must not furnish a trailer
// it invented with entries the file never linked, which is the same principle
// [Document.TrailerSynthesized] already enforces for /ID.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100982.pdf: litho reported neither 6.1.3 t4 nor t5
//     while veraPDF reported both.
func TestRebuild_RecoversInfoFromEarlierTrailer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("a stub last trailer takes /Info from the earlier one", func(t *testing.T) {
		t.Parallel()
		data := stubLastTrailerPDF()
		doc, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatalf("NewDocument: %v", err)
		}
		if !doc.Rebuilt {
			t.Fatalf("fixture must exercise the rebuild path, got Rebuilt=false")
		}
		if doc.TrailerSynthesized {
			t.Fatalf("a real trailer exists, so it must not be synthesized")
		}
		infoObj, ok := doc.Index.Trailer["Info"]
		if !ok {
			t.Fatalf("/Info was not recovered; trailer = %v", doc.Index.Trailer)
		}
		ref, ok := infoObj.(ast.PdfIndirectRef)
		if !ok || ref.ObjectNum != 3 {
			t.Fatalf("/Info = %v, want a reference to object 3", infoObj)
		}
		info, err := ResolveDict(ctx, doc, infoObj)
		if err != nil || info == nil {
			t.Fatalf("recovered /Info does not resolve: %v", err)
		}
		if _, hasCreator := info["Creator"]; !hasCreator {
			t.Errorf("resolved /Info = %v, want the dictionary carrying /Creator", info)
		}
	})

	t.Run("a synthesized trailer gains nothing", func(t *testing.T) {
		t.Parallel()
		data := noTrailerPDF()
		doc, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatalf("NewDocument: %v", err)
		}
		if !doc.TrailerSynthesized {
			t.Fatalf("fixture must exercise the synthesized path, got TrailerSynthesized=false")
		}
		if _, hasInfo := doc.Index.Trailer["Info"]; hasInfo {
			t.Errorf("a trailer litho invented must not gain /Info, got %v", doc.Index.Trailer)
		}
	})

	t.Run("a healthy file is untouched", func(t *testing.T) {
		t.Parallel()
		data := minimalPDF()
		doc, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatalf("NewDocument: %v", err)
		}
		if doc.Rebuilt {
			t.Errorf("a valid xref must not rebuild")
		}
		if _, hasInfo := doc.Index.Trailer["Info"]; hasInfo {
			t.Errorf("the fixture declares no /Info, so none may appear: %v", doc.Index.Trailer)
		}
	})
}

// TestRebuild_RecoversInfoFromTheOldestOfManyTrailers asserts that /Info comes
// back from the only trailer that states it however many stubs follow, and with
// a stub cut by the end of a chunk of the scan.
func TestRebuild_RecoversInfoFromTheOldestOfManyTrailers(t *testing.T) {
	t.Parallel()

	head := "%PDF-1.4\n" +
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
		"2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n" +
		"3 0 obj\n<< /Creator (Acme) >>\nendobj\n" +
		"trailer<< /Size 4 /Info 3 0 R /Root 1 0 R >>\n"
	data := []byte(head + strings.Repeat(" ", scanChunkSize-len(head)-3) +
		strings.Repeat("trailer<< /Size 4 /ID [<aa> <aa>] >>\n", 40) + "startxref\n0\n%%EOF\n")
	doc, err := NewDocument(t.Context(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Rebuilt {
		t.Fatal("fixture must exercise the rebuild path, got Rebuilt=false")
	}
	if ref, _ := doc.Index.Trailer["Info"].(ast.PdfIndirectRef); ref.ObjectNum != 3 {
		t.Errorf("/Info = %v, want a reference to object 3", doc.Index.Trailer["Info"])
	}
}

// TestRebuild_FindsTheTrailerPastALongTable asserts that the trailer a startxref
// pointer leads to is read whatever the length of the table before it, and that
// a pointer far from the end of the file is followed when nothing newer gives a
// trailer.
func TestRebuild_FindsTheTrailerPastALongTable(t *testing.T) {
	t.Parallel()

	objects := "%PDF-1.4\n" +
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
		"2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n"
	table := "xref\n0 1\n" + strings.Repeat("0000000000 65535 f \n", 5000)
	pointer := fmt.Sprintf("startxref\n%d\n%%%%EOF\n", len(objects))
	for name, tc := range map[string]struct {
		data string
		mark ast.PdfInt
	}{
		"long table": {
			objects + table + "trailer\n<< /Size 3 /Root 1 0 R /Mark 1 >>\n" + pointer + "trailer\n<< /Size 3 /Mark 2 >>\n",
			1,
		},
		"stream far from the end": {
			objects + "9 0 obj\n<< /Type /XRef /Mark 3 >>\nstream\nendstream\nendobj\n" + pointer + strings.Repeat("%", 2*recoveryTailBytes),
			3,
		},
		"stream behind white space": {
			objects + strings.Repeat(" ", 2000) + "9 0 obj\n<< /Type /XRef /Mark 4 >>\nstream\nendstream\nendobj\n" + pointer,
			4,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc := &Document{r: strings.NewReader(tc.data), size: int64(len(tc.data)), Logger: NopLogger()}
			if err := doc.rebuildXRef(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := doc.Index.Trailer["Mark"]; got != tc.mark {
				t.Errorf("the rebuild read trailer %v, want the one marked %d", doc.Index.Trailer, tc.mark)
			}
		})
	}
}

// TestRebuild_ReadsEachTrailerOnce asserts that a rebuild over many trailers and
// cross-reference streams left open reads the file a bounded number of times:
// each candidate ends at the next one.
func TestRebuild_ReadsEachTrailerOnce(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	const candidates = 2000
	for i := range candidates {
		at := b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n<< /A 1 /B [\n", i+1)
		fmt.Fprintf(&b, "trailer << /A 1 /B [\nstartxref %d\n%%%%EOF\n", at)
	}
	data := &countingReader{ReaderAt: strings.NewReader(b.String())}
	doc := &Document{r: data, size: int64(b.Len()), Logger: NopLogger()}
	if err := doc.rebuildXRef(t.Context()); err != nil {
		t.Fatal(err)
	}
	if data.bytes > 20*int64(b.Len()) {
		t.Errorf("the rebuild read %d bytes of a file of %d", data.bytes, b.Len())
	}
}

// TestRebuild_ReadsWhatPointersShareOnce asserts that startxref pointers to as
// many bytes of one object, of the white space before it or of what precedes
// that, and pointers to one table, read the file a bounded number of times, and
// that a cancelled context reads nothing for them.
func TestRebuild_ReadsWhatPointersShareOnce(t *testing.T) {
	t.Parallel()

	const (
		pointers = 1000
		filler   = 200_000
	)
	for name, body := range map[string]string{
		"inside an object":      "1 0 obj\n" + strings.Repeat("(", pointers) + strings.Repeat("1 ", filler/2),
		"white space before it": "%" + strings.Repeat(" ", filler) + "\n1 0 obj\n[" + strings.Repeat("1 ", filler/2),
		"before white space":    strings.Repeat("x", pointers) + strings.Repeat(" ", filler) + "1 0 obj\n[",
		"one table": "1 0 obj\n<<>>\nendobj" + strings.Repeat(" ", pointers) + "xref\n0 0\ntrailer\n[" +
			strings.Repeat("1 ", filler/2),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var b strings.Builder
			b.WriteString("%PDF-1.4\n" + body + "\n")
			start := len("%PDF-1.4\n")
			if name == "one table" {
				start = strings.Index(b.String(), " xref") - pointers + 10
			}
			for i := range pointers {
				fmt.Fprintf(&b, "startxref %d\n%%%%EOF\n", start+i)
			}
			data := &countingReader{ReaderAt: strings.NewReader(b.String())}
			doc := &Document{r: data, size: int64(b.Len()), Logger: NopLogger()}
			if err := doc.rebuildXRef(t.Context()); err != nil {
				t.Fatal(err)
			}
			if data.bytes > 10*int64(b.Len()) {
				t.Errorf("the rebuild read %d bytes of a file of %d", data.bytes, b.Len())
			}

			found, err := doc.scanForRebuild(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			data.bytes = 0
			doc.trailerViaStartXRef(ctx, found, found.eofs, make(map[int64]struct{}))
			if data.bytes != 0 {
				t.Errorf("a cancelled context read %d bytes", data.bytes)
			}
		})
	}
}

// countingReader counts the bytes read through it.
type countingReader struct {
	io.ReaderAt
	bytes int64
}

func (r *countingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, off)
	r.bytes += int64(n)
	return n, err
}

// TestRebuild_TrailerInfoScanHonoursCancellation pins that the search for /Info
// stops once the caller cancels. It parses every trailer of the document, so on
// a file full of them an unbounded run would keep working long after the request
// that wanted it went away.
func TestRebuild_TrailerInfoScanHonoursCancellation(t *testing.T) {
	t.Parallel()

	data := stubLastTrailerPDF()
	doc, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}

	found, err := doc.scanForRebuild(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	// Control: the same document does offer a recoverable /Info under a live
	// context, so the cancelled arm below reports cancellation rather than an
	// unrelated failure to find a trailer.
	if _, ok := doc.findTrailerInfoRef(context.Background(), found); !ok {
		t.Fatalf("fixture must offer a recoverable /Info under a live context")
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := doc.findTrailerInfoRef(cancelled, found); ok {
		t.Errorf("a cancelled context must stop the trailer scan")
	}
}

// TestRebuild_RecoverTrailerHonoursCancellation pins that the trailer search
// stops once the caller cancels: it walks every %%EOF marker of the file.
func TestRebuild_RecoverTrailerHonoursCancellation(t *testing.T) {
	t.Parallel()

	data := minimalPDF()
	doc, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}

	found, err := doc.scanForRebuild(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	// Control: a live context does locate the trailer, so the cancelled arm
	// below reports cancellation rather than an unrelated failure to find one.
	dict, err := doc.recoverTrailer(context.Background(), found)
	if err != nil || dict == nil {
		t.Fatalf("recoverTrailer under a live context: dict=%v err=%v", dict, err)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doc.recoverTrailer(cancelled, found); !errors.Is(err, context.Canceled) {
		t.Errorf("recoverTrailer(cancelled) error = %v, want one wrapping context.Canceled", err)
	}
}
