package epub

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// testFace builds a face covering printable ASCII, every glyph half an em
// wide.
func testFace(family string) []byte {
	glyphs := []fontbuild.Glyph{{Name: "space", Unicode: ' ', Advance: 500, Empty: true}}
	for r := rune('!'); r <= '~'; r++ {
		glyphs = append(glyphs, fontbuild.Glyph{Name: fmt.Sprintf("uni%04X", r), Unicode: r, Advance: 500})
	}
	return fontbuild.TrueType{
		PostScriptName: strings.ReplaceAll(family, " ", "") + "-Regular",
		Family:         family,
		Subfamily:      "Regular",
		NotdefAdvance:  500,
		Glyphs:         glyphs,
	}.Build()
}

var (
	sharedFontsOnce sync.Once
	sharedFonts     *text.Fonts
	errSharedFonts  error
	// sharedFontsDir is the directory testFonts made, "" when it made none.
	sharedFontsDir string
)

// TestMain removes the directory of the test face once the tests end: the
// index reads the face's file on first use, so no single test owns it.
func TestMain(m *testing.M) {
	code := m.Run()
	sharedFontsOnce.Do(func() {})
	if sharedFontsDir != "" {
		os.RemoveAll(sharedFontsDir)
	}
	os.Exit(code)
}

// testFonts returns an index of the test face, built once for the package.
func testFonts(t testing.TB) *text.Fonts {
	t.Helper()
	sharedFontsOnce.Do(func() {
		dir, err := os.MkdirTemp("", "litho-epub-fonts")
		if err != nil {
			errSharedFonts = err
			return
		}
		sharedFontsDir = dir
		if err := os.WriteFile(filepath.Join(dir, "test_serif.ttf"), testFace("Test Serif"), 0o600); err != nil {
			errSharedFonts = err
			return
		}
		sharedFonts, errSharedFonts = text.NewFonts(context.Background(), nil, []string{dir})
	})
	if errSharedFonts != nil {
		t.Fatal(errSharedFonts)
	}
	return sharedFonts
}

// file is an entry of a book under test.
type file struct{ name, data string }

const container = `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OPS/book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`

// xhtml returns a content document of the body body and the head head.
func xhtml(head, body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>t</title>` + head + `</head><body>` + body + `</body></html>`
}

// opf returns a package document.
func opf(metadata, manifest, spine string) string {
	return `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/" version="3.0" unique-identifier="id"><metadata><dc:identifier id="id">urn:uuid:01234567-89ab-cdef-0123-456789abcdef</dc:identifier>` + metadata + `</metadata><manifest>` + manifest + `</manifest>` + spine + `</package>`
}

// item returns a manifest item of a file of OPS, its id the file's name.
func item(href string, attrs ...string) string {
	kind := "application/xhtml+xml"
	switch filepath.Ext(href) {
	case ".png":
		kind = "image/png"
	case ".svg":
		kind = "image/svg+xml"
	case ".css":
		kind = "text/css"
	case ".ncx":
		kind = "application/x-dtbncx+xml"
	case ".ttf":
		kind = "font/ttf"
	}
	return `<item id="` + href + `" href="` + href + `" media-type="` + kind + `" ` + strings.Join(attrs, " ") + `/>`
}

// chapters returns a book of the content documents docs, named c0.xhtml on,
// its metadata and manifest extended by metadata and manifest, with the
// files more.
func chapters(metadata, manifest string, docs []string, more ...file) []file {
	files := []file{{"mimetype", "application/epub+zip"}, {containerPath, container}}
	refs := ""
	for i, d := range docs {
		name := fmt.Sprintf("c%d.xhtml", i)
		manifest += item(name)
		refs += `<itemref idref="` + name + `"/>`
		files = append(files, file{"OPS/" + name, d})
	}
	files = append(files, file{"OPS/book.opf", opf(metadata, manifest, "<spine>"+refs+"</spine>")})
	return append(files, more...)
}

// zipped returns the archive of files, in their order.
func zipped(t testing.TB, files []file) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range files {
		e, err := w.Create(f.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Write([]byte(f.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// convert converts the book of files, failing the test on an error.
func convert(t *testing.T, files []file, opts Options) *typeset.Document {
	t.Helper()
	doc, err := Convert(context.Background(), bytes.NewReader(zipped(t, files)), testFonts(t), opts)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	return doc
}

// fragments returns every fragment of the page pg, those of its groups too.
func fragments(pg *typeset.Page) []typeset.Fragment {
	var out []typeset.Fragment
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			out = append(out, f)
			if g, ok := f.(*typeset.Group); ok {
				if g.Late != nil {
					late, err := g.Late.Draw(context.Background())
					if err != nil {
						panic(err)
					}
					walk(late)
				}
				walk(g.Content)
			}
		}
	}
	walk(pg.Content)
	return out
}

// textRuns returns the text runs of the page pg.
func textRuns(pg *typeset.Page) []*typeset.Text {
	var out []*typeset.Text
	for _, f := range fragments(pg) {
		if r, ok := f.(*typeset.Text); ok {
			out = append(out, r)
		}
	}
	return out
}

// pageText returns the characters of the page pg, a space between two runs.
func pageText(pg *typeset.Page) string {
	var runs []string
	for _, r := range textRuns(pg) {
		var b strings.Builder
		for i := range r.Glyphs {
			b.WriteString(r.GlyphText(i))
		}
		runs = append(runs, b.String())
	}
	return strings.Join(strings.Fields(strings.Join(runs, " ")), " ")
}

// pageTexts returns the text of each page of doc.
func pageTexts(doc *typeset.Document) []string {
	out := make([]string, len(doc.Pages))
	for i, pg := range doc.Pages {
		out[i] = pageText(pg)
	}
	return out
}

// images returns the pictures of the page pg.
func images(pg *typeset.Page) []*typeset.Image {
	var out []*typeset.Image
	for _, f := range fragments(pg) {
		if i, ok := f.(*typeset.Image); ok {
			out = append(out, i)
		}
	}
	return out
}

// outlineText returns the titles and pages of entries, nested in brackets.
func outlineText(entries []typeset.Outline) string {
	var parts []string
	for _, e := range entries {
		s := fmt.Sprintf("%s@%d", e.Title, e.Dest.Page)
		if len(e.Kids) > 0 {
			s += "(" + outlineText(e.Kids) + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

// warned reports whether doc carries a warning of code whose message holds
// part.
func warned(doc *typeset.Document, code warn.Code, part string) bool {
	for _, w := range doc.Warnings {
		if w.Code == code && strings.Contains(w.Message, part) {
			return true
		}
	}
	return false
}

var testColor = color.RGBA{R: 255, A: 255}

// pngOf returns a PNG picture of one colour.
func pngOf(t testing.TB, w, h int, c color.Color) string {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		m.Set(i%w, i/w, c)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// zipBomb returns an archive of the files and of an entry name that
// inflates to size bytes: spaces, after noise bytes of noise each MiB that
// keep the entry under the ratio a package refuses.
func zipBomb(t testing.TB, files []file, name string, size int64, noise int) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range files {
		e, err := w.Create(f.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Write([]byte(f.data)); err != nil {
			t.Fatal(err)
		}
	}
	e, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	block := bytes.Repeat([]byte(" "), 1<<20)
	x := uint32(1)
	for i := range noise {
		x = x*1664525 + 1013904223
		block[i] = 'a' + byte(x>>27)%26
	}
	for n := int64(0); n < size; n += int64(len(block)) {
		if _, err := e.Write(block); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
