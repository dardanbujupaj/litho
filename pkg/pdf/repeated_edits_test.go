package pdf

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// textFont builds a TrueType program named name that covers the letters of
// letters.
func textFont(name, family, style, letters string) []byte {
	var glyphs []fontbuild.Glyph
	for _, r := range letters {
		glyphs = append(glyphs, fontbuild.Glyph{Name: fmt.Sprintf("uni%04X", r), Unicode: r, Advance: 600})
	}
	return fontbuild.TrueType{PostScriptName: name, Family: family, Subfamily: style, Glyphs: glyphs, NotdefAdvance: 500}.Build()
}

// countingFS counts the files opened.
type countingFS struct {
	fs.FS
	opened int
}

func (c *countingFS) Open(name string) (fs.File, error) {
	if strings.HasSuffix(name, ".ttf") {
		c.opened++
	}
	return c.FS.Open(name)
}

// twoFieldsPDF builds a page with two text fields, a and b.
func twoFieldsPDF() []byte {
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R] /DA (/Helv 9 Tf 0 g) >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Annots [4 0 R 5 0 R] >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (a) /Rect [10 10 190 40] /F 4 >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (b) /Rect [10 50 190 80] /F 4 >>",
	})
}

// TestWriter_RepeatedEditsShareAFont pins that the stamps and the form fields
// of one write that draw with one program read it once and embed it once, and
// that each still draws its own text.
func TestWriter_RepeatedEditsShareAFont(t *testing.T) {
	t.Parallel()
	program := textFont("TestSans", "Test Sans", "Regular", "СУВОРАБГ")
	font, err := NewTTFFont(t.Context(), program)
	if err != nil {
		t.Fatal(err)
	}
	source := func() (*countingFS, FontSource) {
		fsys := &countingFS{FS: fstest.MapFS{"a.ttf": &fstest.MapFile{Data: program}}}
		return fsys, NewFontFileSource(fsys)
	}
	words := []string{"СУВОР", "АБ", "ГА"}

	check := func(t *testing.T, out []byte, fonts int, texts ...string) {
		t.Helper()
		if n := bytes.Count(out, []byte("/FontFile2 ")); n != fonts {
			t.Errorf("the output embeds %d fonts, want %d", n, fonts)
		}
		r := openBytes(t, out)
		defer r.Close()
		text, err := r.ExtractAllText(t.Context(), WithArtifacts())
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range texts {
			if !strings.Contains(text, want) {
				t.Errorf("the pages extract %q, want %q among it", text, want)
			}
		}
	}

	t.Run("stamps with a font program", func(t *testing.T) {
		t.Parallel()
		out := writeQueued(t, threePagePDF(), func(w *Writer) {
			for i, word := range words {
				if err := w.StampText(TextStamp{Text: word, X: 20, Y: 20, Font: font}, i+1); err != nil {
					t.Fatal(err)
				}
			}
		})
		check(t, out, 1, words...)
	})

	t.Run("stamps with offered fonts", func(t *testing.T) {
		t.Parallel()
		fsys, src := source()
		out := writeQueued(t, threePagePDF(), func(w *Writer) {
			for i, word := range words {
				if err := w.StampText(TextStamp{Text: word, X: 20, Y: 20, Fonts: src}, i+1); err != nil {
					t.Fatal(err)
				}
			}
		})
		check(t, out, 1, words...)
		// The index opens the file once, and the write reads it once.
		if fsys.opened != 2 {
			t.Errorf("the font file was opened %d times, want 2", fsys.opened)
		}
	})

	t.Run("fields and stamps, flattened in between", func(t *testing.T) {
		t.Parallel()
		_, src := source()
		out := writeQueued(t, twoFieldsPDF(), func(w *Writer) {
			w.SetFormField("a", words[0], WithFieldFonts(src))
			w.SetFormField("b", words[1], WithFieldFonts(src))
			w.FlattenForm()
			if err := w.StampText(TextStamp{Text: words[2], X: 20, Y: 90, Fonts: src}); err != nil {
				t.Fatal(err)
			}
		})
		check(t, out, 1, words...)
	})

	t.Run("a standard font", func(t *testing.T) {
		t.Parallel()
		out := writeQueued(t, threePagePDF(), func(w *Writer) {
			for i := range 3 {
				if err := w.StampText(TextStamp{Text: fmt.Sprint("Page ", i+1), X: 20, Y: 20, Font: FontTimesBold}, i+1); err != nil {
					t.Fatal(err)
				}
			}
		})
		check(t, out, 0, "Page 1", "Page 2", "Page 3")
		if n := bytes.Count(out, []byte("/BaseFont/Times-Bold")) + bytes.Count(out, []byte("/BaseFont /Times-Bold")); n != 1 {
			t.Errorf("the output holds %d Times-Bold fonts, want 1", n)
		}
	})
}

// TestWriter_RepeatedEditsChooseTheirOwnFont pins that a call takes the font
// its own request matches best, as it does alone, and not one an earlier call
// drew with because that one covers its text too.
func TestWriter_RepeatedEditsChooseTheirOwnFont(t *testing.T) {
	t.Parallel()
	src := NewFontFileSource(fstest.MapFS{
		"bold.ttf":    &fstest.MapFile{Data: textFont("Helvetica-Bold", "Helvetica", "Bold", "АБ")},
		"regular.ttf": &fstest.MapFile{Data: textFont("Helvetica", "Helvetica", "Regular", "АБ")},
	})
	out := writeQueued(t, threePagePDF(), func(w *Writer) {
		for i, font := range []StampFont{FontHelvetica, FontHelveticaBold, FontHelvetica} {
			if err := w.StampText(TextStamp{Text: "АБ", X: 20, Y: 20, Font: font, Fonts: src}, i+1); err != nil {
				t.Fatal(err)
			}
		}
	})
	if n := bytes.Count(out, []byte("/FontFile2 ")); n != 2 {
		t.Errorf("the output embeds %d fonts, want the regular and the bold", n)
	}
}

// TestWriter_AnEditFindsTheFontsWritten pins that an edit which takes no part
// in the run finds the fonts of the ones before it written: until the run
// settles, a font is null, and an edit reading the page would find none.
func TestWriter_AnEditFindsTheFontsWritten(t *testing.T) {
	t.Parallel()
	src := NewFontFileSource(fstest.MapFS{"a.ttf": &fstest.MapFile{Data: textFont("TestSans", "Test Sans", "Regular", "АБВ")}})
	reads := 0
	check := func(_ context.Context, alloc *writer.ObjAllocator, _ *document.Document) error {
		reads++
		fonts := 0
		for num, obj := range alloc.Pending() {
			if dict, _ := obj.(ast.PdfDict); dict["Subtype"] == ast.PdfName("Type0") {
				fonts++
			}
			if _, isNull := obj.(ast.PdfNull); isNull {
				t.Errorf("object %d is null", num)
			}
		}
		if fonts != 1 {
			t.Errorf("%d fonts are written, want 1", fonts)
		}
		return nil
	}
	writeQueued(t, twoFieldsPDF(), func(w *Writer) {
		w.SetFormField("a", "А", WithFieldFonts(src))
		w.queue("test", mutation{apply: check})
		w.SetFormField("b", "Б", WithFieldFonts(src))
		w.queue("test", mutation{apply: check})
	})
	if reads != 2 {
		t.Errorf("the edit ran %d times, want 2", reads)
	}
}
