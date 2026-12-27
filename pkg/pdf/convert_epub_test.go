package pdf

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// testBook returns an EPUB book of two chapters that link to each other,
// with the files more.
func testBook(t testing.TB, more ...string) []byte {
	t.Helper()
	return zipOf(t, append([]string{
		"mimetype", "application/epub+zip",
		"META-INF/container.xml", `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="book.opf"/></rootfiles></container>`,
		"book.opf", `<package xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/" version="3.0"><metadata><dc:title>The Whale</dc:title><dc:creator>Ann</dc:creator><dc:language>en</dc:language></metadata><manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/><item id="b" href="b.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/><itemref idref="b"/></spine></package>`,
		"a.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>a</title></head><body><h1>Loomings</h1><p><a href="b.xhtml#n">a note</a></p></body></html>`,
		"b.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>b</title></head><body><h1>Notes</h1><p id="n">the <a href="a.xhtml">note</a></p></body></html>`,
	}, more...))
}

// zipOf returns an archive of files, each a name and a content.
func zipOf(t testing.TB, files []string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		e, err := w.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Write([]byte(files[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestFromEPUB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	book := testBook(t)
	convert := func(opts ...EPUBOption) []byte {
		t.Helper()
		var out bytes.Buffer
		rep, err := FromEPUB(bytes.NewReader(book), append(opts, WithConvertFontDirs(convertFontDir(t)))...).WriteTo(ctx, &out)
		if err != nil {
			t.Fatalf("WriteTo: %v", err)
		}
		if rep.Pages != 2 || len(rep.Warnings) != 0 {
			t.Errorf("report %+v", rep)
		}
		return out.Bytes()
	}
	data := convert(WithFooter(models.PageBand{HTML: "<p>", CSS: `p::after { content: string(document-title) " " counter(page) " of " counter(pages) }`}))
	got := bandTexts(t, data)
	for i, want := range [][]string{{"Loomings", "a note", "The Whale 1 of 2"}, {"Notes", "the note", "The Whale 2 of 2"}} {
		for _, w := range want {
			if !strings.Contains(got[i], w) {
				t.Errorf("page %d: text %q lacks %q", i+1, got[i], w)
			}
		}
	}
	r := openBytes(t, data)
	meta, err := r.Metadata(ctx)
	if err != nil || meta["Title"] != "The Whale" || meta["Author"] != "Ann" {
		t.Errorf("metadata %v, %v", meta, err)
	}
	if !bytes.Equal(convert(), convert()) {
		t.Error("two conversions of one book differ")
	}
	if !bytes.Contains(convert(WithConvertVersion("1.4")), []byte("%PDF-1.4")) {
		t.Error("the version asked is not the one written")
	}
}

func TestFromEPUB_Errors(t *testing.T) {
	t.Parallel()
	book := testBook(t)
	for name, tc := range map[string]struct {
		src  []byte
		opts []EPUBOption
		want error
	}{
		"no book":        {src: []byte("no"), want: ErrConvertMalformed},
		"copy-protected": {src: testBook(t, "META-INF/rights.xml", "<rights/>"), want: ErrConvertEncrypted},
		"past the pages": {src: book, opts: []EPUBOption{WithConvertLimits(models.Limits{MaxConvertPages: 1})}, want: ErrConvertTooManyPages},
		"past the input": {src: book, opts: []EPUBOption{WithConvertLimits(models.Limits{MaxConvertInputBytes: 100})}, want: ErrConvertInputTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			_, err := FromEPUB(bytes.NewReader(tc.src), append(tc.opts, WithConvertFontDirs(convertFontDir(t)))...).WriteTo(context.Background(), &out)
			if !errors.Is(err, tc.want) || !IsInvalidInput(err) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if out.Len() != 0 {
				t.Errorf("%d bytes written", out.Len())
			}
		})
	}
}

// longBook returns a book of n chapters of a page.
func longBook(t *testing.T, n int) []byte {
	t.Helper()
	var items, refs strings.Builder
	files := []string{"mimetype", "application/epub+zip",
		"META-INF/container.xml", `<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="book.opf"/></rootfiles></container>`}
	for i := range n {
		fmt.Fprintf(&items, `<item id="c%d" href="c%d.xhtml" media-type="application/xhtml+xml"/>`, i, i)
		fmt.Fprintf(&refs, `<itemref idref="c%d"/>`, i)
		files = append(files, fmt.Sprintf("c%d.xhtml", i), fmt.Sprintf(`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>c</title></head><body><h1>Chapter %d</h1></body></html>`, i))
	}
	return zipOf(t, append(files, "book.opf", `<package xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/" version="3.0"><metadata><dc:title>Long</dc:title></metadata><manifest>`+items.String()+`</manifest><spine>`+refs.String()+`</spine></package>`))
}

// TestFromEPUB_PageCountUnderALowLimit shows the page count in the footer of a
// book of many chapters: with the memory to keep the footers they are drawn at
// the end, in a form of their own; under a limit that does not leave it, the
// book is laid out twice and nothing is kept, at a lower peak.
func TestFromEPUB_PageCountUnderALowLimit(t *testing.T) {
	t.Parallel()
	const chapters = 300
	book := longBook(t, chapters)
	convert := func(limit int64) ([]byte, int64) {
		t.Helper()
		var out bytes.Buffer
		var tr *limits.Trace
		rep, err := FromEPUB(bytes.NewReader(book), WithConvertFontDirs(convertFontDir(t)), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: limit}), withBudgetTrace(&tr),
			WithFooter(models.PageBand{HTML: "<p>", CSS: `p::after { content: counter(page) " of " counter(pages) }`})).WriteTo(t.Context(), &out)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Pages != chapters {
			t.Errorf("%d pages", rep.Pages)
		}
		peak, _ := tr.Peak()
		return out.Bytes(), peak
	}
	kept, high := convert(0)
	twice, low := convert(24 << 20)
	if !bytes.Contains(kept, []byte("/Subtype /Form")) && !bytes.Contains(kept, []byte("/Subtype/Form")) {
		t.Error("the footers are not drawn at the end")
	}
	if bytes.Contains(twice, []byte("/Subtype /Form")) || bytes.Contains(twice, []byte("/Subtype/Form")) {
		t.Error("the footers are drawn at the end past their share of the memory")
	}
	if low >= high {
		t.Errorf("the low limit peaks at %d bytes, the default at %d", low, high)
	}
	a, b := bandTexts(t, kept), bandTexts(t, twice)
	for i := range chapters {
		if want := fmt.Sprintf("%d of %d", i+1, chapters); !strings.Contains(a[i], want) || a[i] != b[i] {
			t.Errorf("page %d: texts %q and %q, want both with %q", i+1, a[i], b[i], want)
		}
	}
}
