package pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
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

// sharedSourcePDF builds pages pages that share a content stream, a font, an
// image and a layer. Each has a link of its own to the next page and a text
// field, and page i draws a form of its own that draws the image. With marked,
// every page also draws one form carrying /StructParents.
func sharedSourcePDF(pages int, marked bool) []byte {
	content := "BT /F1 12 Tf 20 60 Td (shared words) Tj ET /Fm Do /OC /L1 BDC 0 0 5 5 re f EMC"
	marks := ""
	if marked {
		content += " /Mk Do"
		marks = "/Mk 8 0 R "
	}
	stream := func(dict, data string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
	}
	const fixed = 8
	page := func(i int) int { return fixed + 1 + 4*i }
	var kids, fields strings.Builder
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", page(i))
		fmt.Fprintf(&fields, "%d 0 R ", page(i)+2)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [" + fields.String() + "] /DA (/Helv 9 Tf 0 g) >> " +
			"/OCProperties << /OCGs [7 0 R] /D << /Name (Layers) /Order [7 0 R] /OFF [7 0 R] >> >> >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), pages),
		stream("", content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Courier >>",
		stream("/Type /XObject /Subtype /Image /Width 2 /Height 2 /BitsPerComponent 8 /ColorSpace /DeviceGray", "\x01\x40\x80\xc0"),
		"<< /Type /ExtGState /ca 1 >>",
		"<< /Type /OCG /Name (Layer) >>",
		stream("/Type /XObject /Subtype /Form /BBox [0 0 5 5] /StructParents 0", "/P <</MCID 0>> BDC 0 0 1 1 re f EMC"),
	}
	for i := range pages {
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Contents 3 0 R /Annots [%d 0 R %d 0 R] "+
				"/Resources << /Font << /F1 4 0 R >> /ExtGState << /G 6 0 R >> /Properties << /L1 7 0 R >> /XObject << %s/Fm %d 0 R >> >> >>",
				page(i)+1, page(i)+2, marks, page(i)+3),
			fmt.Sprintf("<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /Dest [%d 0 R /Fit] >>", page((i+1)%pages)),
			fmt.Sprintf("<< /Type /Annot /Subtype /Widget /FT /Tx /T (f%d) /Rect [10 10 90 30] /F 4 >>", i+1),
			stream(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 200 100] /Resources << /XObject << /Im 5 0 R >> >> /PageOf %d", i+1),
				"q 20 0 0 20 100 40 cm /Im Do Q"),
		)
	}
	return buildPDF(objs)
}

// objectCounts returns how many objects of data hold each of marks.
func objectCounts(t *testing.T, data []byte, marks ...string) []int {
	t.Helper()
	counts := make([]int, len(marks))
	for i, mark := range marks {
		counts[i] = bytes.Count(data, []byte(mark))
	}
	return counts
}

// checkCopies checks that data holds pages pages, each with its own widget and
// the number of links given, one of every object of [sharedSourcePDF] no page
// owns, and forms of the forms the pages draw.
func checkCopies(t *testing.T, data []byte, pages, forms, links int) {
	t.Helper()
	marks := []string{"/Subtype /Image", "/BaseFont /Courier", "/Type /ExtGState", "/Type /OCG", "/PageOf", "/Subtype /Link", "/Subtype /Widget"}
	want := []int{1, 1, 1, 1, forms, pages * links, pages}
	for i, n := range objectCounts(t, data, marks...) {
		if n != want[i] {
			t.Errorf("the output holds %d of %s, want %d", n, marks[i], want[i])
		}
	}
	if n := bytes.Count(data, []byte("(shared words)")); n != 1 {
		t.Errorf("the output holds the page content %d times, want once", n)
	}
	r := openBytes(t, data)
	defer r.Close()
	resolved, err := r.resolvePages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved) != pages {
		t.Fatalf("the output has %d pages, want %d", len(resolved), pages)
	}
	seen := make(map[int]bool)
	for i, page := range resolved {
		annots, _ := page.Dict["Annots"].(ast.PdfArray)
		if len(annots) != links+1 {
			t.Fatalf("page %d has %d annotations, want %d", i+1, len(annots), links+1)
		}
		for _, obj := range append(ast.PdfArray{page.Ref}, annots...) {
			ref, _ := obj.(ast.PdfIndirectRef)
			if seen[ref.ObjectNum] {
				t.Errorf("page %d shares object %d with another page", i+1, ref.ObjectNum)
			}
			seen[ref.ObjectNum] = true
		}
		text, err := r.ExtractText(t.Context(), i+1)
		if err != nil || !strings.Contains(text, "shared words") {
			t.Errorf("page %d reads %q (%v)", i+1, text, err)
		}
	}
	catalog, err := document.ResolveCatalog(t.Context(), r.doc)
	if err != nil {
		t.Fatal(err)
	}
	layers, _ := document.ResolveDict(t.Context(), r.doc, catalog.Dict["OCProperties"])
	if groups, _ := document.ResolveArray(t.Context(), r.doc, layers["OCGs"]); len(groups) != 1 {
		t.Errorf("/OCGs lists %d layers, want 1", len(groups))
	}
}

// TestWriter_RepeatedCopiesShareTheSource pins that what the pages of a source
// share is written once for all the insertions, all the PDF stamps, or all the
// listings of a merge that take pages from it, and that each page keeps what
// belongs to it.
func TestWriter_RepeatedCopiesShareTheSource(t *testing.T) {
	t.Parallel()
	const pages = 3

	t.Run("insertions", func(t *testing.T) {
		t.Parallel()
		src := openBytes(t, sharedSourcePDF(pages, false))
		defer src.Close()
		out := writeQueued(t, threePagePDF(), func(w *Writer) {
			w.DeletePages(2, 3)
			for i := range pages {
				if err := w.InsertPages(1, src, i+1); err != nil {
					t.Fatal(err)
				}
			}
			w.DeletePages(1)
			// One copy of the source is read, and asked once for the
			// signatures the output drops.
			for _, doc := range w.pageSources() {
				if doc != w.pageSources()[0] {
					t.Error("the insertions read a copy of the source each")
				}
			}
		})
		// The page each link opens is none of its insertion.
		checkCopies(t, out, pages, pages, 0)
	})

	t.Run("merge", func(t *testing.T) {
		t.Parallel()
		src := openBytes(t, sharedSourcePDF(pages, false))
		defer src.Close()
		for _, opts := range [][]WriteOption{nil, {WithDedup()}} {
			var out bytes.Buffer
			if err := Merge(t.Context(), []*Reader{src, src, src}, &out, opts...); err != nil {
				t.Fatal(err)
			}
			checkCopies(t, out.Bytes(), 3*pages, pages, 1)
		}
	})

	for _, marked := range []bool{false, true} {
		t.Run(fmt.Sprintf("stamps, marked form %t", marked), func(t *testing.T) {
			t.Parallel()
			src := openBytes(t, sharedSourcePDF(pages, marked))
			defer src.Close()
			out := writeQueued(t, threePagePDF(), func(w *Writer) {
				// The second round draws the forms the first one wrote.
				for i := range 2 * pages {
					if err := w.StampPDF(PDFStamp{Source: src, Page: i%pages + 1, X: float64(i)}, i%pages+1); err != nil {
						t.Fatal(err)
					}
				}
			})
			counts := objectCounts(t, out, "/Subtype /Image", "/BaseFont /Courier", "(shared words)", "/StructParents 0")
			want := []int{1, 1, pages, 0}
			if marked {
				// A form carrying /StructParents is referenced once (ISO
				// 14289-1, 7.20).
				want[3] = pages
			}
			for i := range want {
				if counts[i] != want[i] {
					t.Errorf("counts are %v, want %v", counts, want)
					break
				}
			}
		})
	}
}

// TestWriter_InsertionsOfARunReadAsOneByOne pins that insertions applied
// together, which write the page labels and the structure tree once, write what
// they do when each finds the one before it written.
func TestWriter_InsertionsOfARunReadAsOneByOne(t *testing.T) {
	t.Parallel()
	type insertion struct {
		pos   int
		src   int
		pages []int
	}
	labelled := "/PageLabels << /Nums [0 << /S /r >>] >>"
	documents := [][]byte{splitSourcePDF(6), taggedThreePagePDF("en"), untaggedPDF(), labelledPDF(3, labelled), threePagePDF()}
	insertions := []insertion{{1, 2, nil}, {3, 0, []int{2, 4, 2}}, {0, 1, []int{3}}, {2, 3, []int{2}}, {3, 0, []int{1}}, {1, 1, []int{1, 2}}, {2, 4, []int{2}}}
	noop := func(context.Context, *writer.ObjAllocator, *document.Document) error { return nil }

	for i, target := range [][]byte{threePagePDF(), taggedThreePagePDF("fr"), labelledPDF(3, labelled), splitSourcePDF(3)} {
		for _, deletes := range []bool{false, true} {
			write := func(oneByOne bool) []byte {
				return writeQueued(t, target, func(w *Writer) {
					if deletes {
						w.DeletePages(2)
					}
					for _, in := range insertions {
						src := openBytes(t, documents[in.src])
						t.Cleanup(func() { src.Close() })
						if err := w.InsertPages(in.pos, src, in.pages...); err != nil {
							t.Fatal(err)
						}
						if oneByOne {
							w.queue("test", mutation{apply: noop})
						}
					}
				})
			}
			together, oneByOne := write(false), write(true)
			if !bytes.Equal(together, oneByOne) {
				t.Errorf("target %d, page deleted %t: the outputs differ: %d and %d bytes", i, deletes, len(together), len(oneByOne))
			}
		}
	}
}

// TestWriter_RepeatedStampsShareAnImage pins that the stamps of one write that
// draw one image embed it once, with its soft mask, and that another image is
// another object.
func TestWriter_RepeatedStampsShareAnImage(t *testing.T) {
	t.Parallel()
	encode := func(alpha uint8) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
		img.Set(1, 1, color.NRGBA{R: 200, A: alpha})
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	first, second := encode(10), encode(20)
	out := writeQueued(t, threePagePDF(), func(w *Writer) {
		for i, data := range [][]byte{first, second, first, bytes.Clone(first)} {
			// Each stamp keeps its own size.
			if err := w.StampImage(ImageStamp{Data: data, MimeType: "image/png", X: 10, Y: 10, Width: float64(21 + i)}, i%3+1); err != nil {
				t.Fatal(err)
			}
		}
	})
	if n := bytes.Count(out, []byte("/Subtype /Image")); n != 4 {
		t.Errorf("the output holds %d images, want two and their masks", n)
	}
	r := openBytes(t, out)
	defer r.Close()
	var widths []string
	for i := range 3 {
		page, err := r.resolvePage(t.Context(), i+1)
		if err != nil {
			t.Fatal(err)
		}
		_, ops, release, err := r.readPage(t.Context(), page)
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range ops {
			if op.Operator == "cm" {
				widths = append(widths, fmt.Sprint(document.Float(op.Operands[0])))
			}
		}
		release()
	}
	if want := []string{"21", "24", "22", "23"}; !slices.Equal(widths, want) {
		t.Errorf("the stamps are %v wide, want %v", widths, want)
	}
}

// TestMerge_ListingsOfOneReaderStayApart pins that the pages of a Reader
// listed twice are edited alone, though they draw one image and one content
// stream, and that each listing's links open its own pages.
func TestMerge_ListingsOfOneReaderStayApart(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	const pages = 2
	src := openBytes(t, sharedSourcePDF(pages, false))
	defer src.Close()
	var merged bytes.Buffer
	if err := Merge(ctx, []*Reader{src, src}, &merged); err != nil {
		t.Fatal(err)
	}

	links := func(t *testing.T, data []byte) []int {
		t.Helper()
		r := openBytes(t, data)
		defer r.Close()
		var opened []int
		for i := range 2 * pages {
			annots, err := r.ExtractAnnotations(ctx, i+1)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range annots {
				if a.Subtype == "Link" {
					opened = append(opened, a.DestPage)
				}
			}
		}
		return opened
	}
	if got, want := links(t, merged.Bytes()), []int{2, 1, 4, 3}; !slices.Equal(got, want) {
		t.Errorf("the links open pages %v, want %v", got, want)
	}

	// The region covers the text and the image of page 1.
	edited := writeQueued(t, merged.Bytes(), func(w *Writer) {
		if err := w.StampText(TextStamp{Text: "stamped", X: 20, Y: 80}, 1); err != nil {
			t.Fatal(err)
		}
		w.RotatePages(90, 1)
		if _, err := w.Redact(ctx, []models.RedactRegion{{Page: 1, Rect: [4]float64{0, 35, 200, 75}}}); err != nil {
			t.Fatal(err)
		}
	})
	before, after := openBytes(t, merged.Bytes()), openBytes(t, edited)
	defer before.Close()
	defer after.Close()
	for i := range 2 * pages {
		read := func(r *Reader) (string, []byte) {
			text, err := r.ExtractText(ctx, i+1, WithArtifacts())
			if err != nil {
				t.Fatal(err)
			}
			page, err := r.resolvePage(ctx, i+1)
			if err != nil {
				t.Fatal(err)
			}
			forms, _ := document.ResolveDict(ctx, r.doc, page.DrawResources["XObject"])
			form, _ := document.ResolveObject(ctx, r.doc, forms["Fm"])
			stream, _ := form.(ast.PdfStream)
			res, _ := document.ResolveDict(ctx, r.doc, stream.Dict["Resources"])
			images, _ := document.ResolveDict(ctx, r.doc, res["XObject"])
			image, _ := document.ResolveObject(ctx, r.doc, images["Im"])
			pixels, _ := image.(ast.PdfStream)
			data, _ := r.doc.DecodeStream(ctx, pixels)
			return text, data
		}
		oldText, oldImage := read(before)
		newText, newImage := read(after)
		if i == 0 {
			if strings.Contains(newText, "shared words") || !strings.Contains(newText, "stamped") {
				t.Errorf("page 1 reads %q", newText)
			}
			continue
		}
		if newText != oldText {
			t.Errorf("page %d reads %q after the edit of page 1, want %q", i+1, newText, oldText)
		}
		if len(oldImage) != 4 || !bytes.Equal(newImage, oldImage) {
			t.Errorf("page %d draws the image %v after the edit of page 1, want %v", i+1, newImage, oldImage)
		}
	}
}

// TestWriter_ACopyIsNotSharedPastAnEdit pins that an insertion and a stamp
// bring in what their source holds, not what an edit queued before them made of
// an earlier copy.
func TestWriter_ACopyIsNotSharedPastAnEdit(t *testing.T) {
	t.Parallel()
	src := openBytes(t, sharedSourcePDF(2, false))
	defer src.Close()
	// The edit blanks every image queued so far, in place.
	blank := func(_ context.Context, alloc *writer.ObjAllocator, _ *document.Document) error {
		for num, obj := range alloc.Pending() {
			if s, _ := obj.(ast.PdfStream); s.Dict["Subtype"] == ast.PdfName("Image") {
				alloc.AllocAt(num, ast.NewStream(s.Dict, make([]byte, 4)))
			}
		}
		return nil
	}
	for name, edit := range map[string]func(w *Writer, page int) error{
		"insertion": func(w *Writer, page int) error { return w.InsertPages(0, src, page) },
		"stamp":     func(w *Writer, page int) error { return w.StampPDF(PDFStamp{Source: src, Page: page}, page) },
	} {
		out := writeQueued(t, threePagePDF(), func(w *Writer) {
			if err := edit(w, 1); err != nil {
				t.Fatal(err)
			}
			w.queue("test", mutation{apply: blank})
			if err := edit(w, 2); err != nil {
				t.Fatal(err)
			}
		})
		if blanked, whole := bytes.Count(out, make([]byte, 4)), bytes.Count(out, []byte("\x01\x40\x80\xc0")); blanked != 1 || whole != 1 {
			t.Errorf("%s: %d blanked images and %d whole ones, want one of each", name, blanked, whole)
		}
	}
}
