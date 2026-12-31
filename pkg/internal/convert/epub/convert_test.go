package epub

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // the key of the font obfuscation (EPUB 3.3, 4.4.2)
	"errors"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

func TestConvert_Pages(t *testing.T) {
	two := []string{xhtml("", "<p>one</p>"), xhtml("", "<p>two</p>")}
	for _, tc := range []struct {
		scenario string
		files    []file
		want     []string
	}{
		{"each document on a new page", chapters("", "", two), []string{"one", "two"}},
		{"no mimetype entry", chapters("", "", two)[1:], []string{"one", "two"}},
		{"a mimetype of another kind", append([]file{{"mimetype", "text/plain"}}, chapters("", "", two)[1:]...), []string{"one", "two"}},
		{"no container", slices.Delete(chapters("", "", two), 1, 2), []string{"one", "two"}},
		{"a container that is not XML", append([]file{{containerPath, "<<"}}, slices.Delete(chapters("", "", two), 1, 2)...), []string{"one", "two"}},
		{"percent-encoded, nested and absolute paths", []file{
			{containerPath, strings.Replace(container, "OPS/book.opf", "a%20b/book.opf", 1)},
			{"a b/book.opf", opf("", `<item id="a" href="t/ch%201.xhtml" media-type="application/xhtml+xml"/><item id="b" href="../x/y.xhtml" media-type="application/xhtml+xml"/><item id="c" href="/z.xhtml" media-type="application/xhtml+xml"/>`, `<spine><itemref idref="a"/><itemref idref="b"/><itemref idref="c"/></spine>`)},
			{"a b/t/ch 1.xhtml", xhtml("", "one")},
			{"x/y.xhtml", xhtml("", "two")},
			{"z.xhtml", xhtml("", "three")},
		}, []string{"one", "two", "three"}},
		{"names in another case, encoded or with backslashes", []file{
			{containerPath, container},
			{"OPS/book.opf", opf("", item("Text/One.xhtml")+item("two%20x.xhtml")+item("three.xhtml"), `<spine><itemref idref="Text/One.xhtml"/><itemref idref="two%20x.xhtml"/><itemref idref="three.xhtml"/></spine>`)},
			{"OPS/text/one.XHTML", xhtml("", "one")},
			{"OPS/two%20x.xhtml", xhtml("", "two")},
			{`OPS\three.xhtml`, xhtml("", "three")},
		}, []string{"one", "two", "three"}},
		{"a document set apart prints at the end, once", []file{
			{containerPath, container},
			{"OPS/book.opf", opf("", item("a.xhtml")+item("n.xhtml")+item("b.xhtml"), `<spine><itemref idref="a.xhtml"/><itemref idref="n.xhtml" linear="no"/><itemref idref="b.xhtml"/><itemref idref="a.xhtml"/></spine>`)},
			{"OPS/a.xhtml", xhtml("", "a")},
			{"OPS/b.xhtml", xhtml("", "b")},
			{"OPS/n.xhtml", xhtml("", "note")},
		}, []string{"a", "b", "note"}},
		{"a document the package does not hold is left out", chapters("", "", two)[: len(chapters("", "", two))-1 : len(chapters("", "", two))-1], nil},
		{"a fallback in place of a foreign document", []file{
			{containerPath, container},
			{"OPS/book.opf", opf("", `<item id="p" href="p.pdf" media-type="application/pdf" fallback="q"/><item id="q" href="q.pdf" media-type="application/pdf" fallback="f"/>`+`<item id="f" href="f.xhtml" media-type="application/xhtml+xml"/>`, `<spine><itemref idref="p"/></spine>`)},
			{"OPS/p.pdf", "%PDF"}, {"OPS/q.pdf", "%PDF"},
			{"OPS/f.xhtml", xhtml("", "fallback")},
		}, []string{"fallback"}},
		{"not well-formed", chapters("", "", []string{"<html><body><p>one<p>two</b> &nbsp;three</body>"}), []string{"one two three"}},
		{"self-closed elements, CDATA and a bare ampersand", chapters("", "", []string{xhtml("", `<p><a id="x"/>a <b/>b <![CDATA[<c>]]> d & e &mdash;</p>`)}), []string{"a b <c> d & e —"}},
		{"a switch", chapters("", "", []string{xhtml("", `<epub:switch id="s"><epub:case required-namespace="urn:x"><p>case</p></epub:case><epub:default><p>default</p></epub:default></epub:switch>`)}), []string{"default"}},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			if tc.want == nil {
				// The last entry is the package document itself.
				_, err := Convert(t.Context(), bytes.NewReader(zipped(t, tc.files)), testFonts(t), Options{})
				if !errors.Is(err, office.ErrMalformed) {
					t.Fatalf("err = %v, want office.ErrMalformed", err)
				}
				return
			}
			got := pageTexts(convert(t, tc.files, Options{}))
			// The test face has no em dash: its run stands apart.
			if !slices.Equal(got, tc.want) {
				t.Errorf("pages = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConvert_LeavesOutWhatTheBookDoesNotHold(t *testing.T) {
	files := chapters("", "", []string{xhtml("", "one"), xhtml("", "two")})
	files = slices.DeleteFunc(files, func(f file) bool { return f.name == "OPS/c0.xhtml" })
	doc := convert(t, files, Options{})
	if got := pageTexts(doc); !slices.Equal(got, []string{"two"}) {
		t.Errorf("pages = %q", got)
	}
	if !warned(doc, warn.PartMalformed, "c0.xhtml") {
		t.Errorf("warnings = %v, want one of the missing document", doc.Warnings)
	}
}

// TestConvert_LeavesOutFilesOfAnotherKind leaves a spine item that is no text out
// with a warning, whatever type the book states, and says where the links to it
// go.
func TestConvert_LeavesOutFilesOfAnotherKind(t *testing.T) {
	for name, tc := range map[string]struct {
		data string
		want []string
	}{
		"pdf":             {"%PDF-1.7\n1 0 obj\n", []string{"one", "three"}},
		"mp3":             {"ID3\x04\x00\x00\x00\x00", []string{"one", "three"}},
		"text and zeros":  {strings.Repeat(" ", 100) + "<p>two</p>\x00\x00", []string{"one", "two", "three"}},
		"utf-16":          {"<\x00p\x00>\x00t\x00w\x00o\x00", nil},
		"utf-16 and mark": {"\xff\xfe<\x00p\x00>\x00t\x00w\x00o\x00", []string{"one", "two", "three"}},
	} {
		doc := convert(t, chapters("", "", []string{xhtml("", `<a href="c1.xhtml">one</a>`), tc.data, xhtml("", "three")}), Options{})
		if got := pageTexts(doc); tc.want != nil && !slices.Equal(got, tc.want) {
			t.Errorf("%s: pages = %q, want %q", name, got, tc.want)
		}
		out := len(tc.want) == 2
		if warned(doc, warn.ContentUnsupported, "c1.xhtml") != out || warned(doc, warn.LinkUnresolved, "c1.xhtml") != out {
			t.Errorf("%s: warnings = %v", name, doc.Warnings)
		}
	}
}

// TestConvert_FindsNamesInAnotherNormalizationForm reads a document and a
// picture whose names the archive holds decomposed.
func TestConvert_FindsNamesInAnotherNormalizationForm(t *testing.T) {
	doc := convert(t, []file{
		{containerPath, container},
		{"OPS/book.opf", opf("", item("caf\u00e9.xhtml"), "<spine><itemref idref=\"caf\u00e9.xhtml\"/></spine>")},
		{"OPS/cafe\u0301.xhtml", xhtml("", "<p>one</p><img src=\"\u00c9t\u00e9.png\"/>")},
		{"OPS/e\u0301te\u0301.png", pngOf(t, 4, 4, color.Black)},
	}, Options{})
	if got := pageTexts(doc); !slices.Equal(got, []string{"one"}) || len(images(doc.Pages[0])) != 1 {
		t.Errorf("pages %q, %d pictures, warnings %v", got, len(images(doc.Pages[0])), doc.Warnings)
	}
}

func TestConvert_StyleSheetsStayInTheirDocument(t *testing.T) {
	doc := convert(t, chapters("", "", []string{
		xhtml(`<link rel="stylesheet" href="a.css"/><style>p { font-size: 30px }</style>`, "<p>one</p>"),
		xhtml("", "<p>two</p>"),
		`<?xml version="1.0"?><?xml-stylesheet href="a.css" type="text/css"?>` + strings.TrimPrefix(xhtml("", "<p>three</p>"), `<?xml version="1.0" encoding="UTF-8"?>`),
		// The sheet the documents share applies to each under its own media.
		xhtml(`<link rel="stylesheet" href="a.css" media="screen"/>`, "<p>four</p>"),
	}, file{"OPS/a.css", "p { color: #f00 }"}), Options{})
	type look struct {
		size float64
		red  bool
	}
	want := []look{{22.5, true}, {12, false}, {12, true}, {12, false}}
	for i, pg := range doc.Pages {
		r := textRuns(pg)[0]
		if got := (look{r.Size, r.Color == typeset.Color{R: 1, A: 1}}); got != want[i] {
			t.Errorf("page %d: %+v (%+v), want %+v", i+1, got, r.Color, want[i])
		}
	}
}

func TestConvert_SelectsByEPUBType(t *testing.T) {
	doc := convert(t, chapters("", "", []string{xhtml(`<style>@namespace epub "http://www.idpf.org/2007/ops"; [epub|type~="note"] { font-size: 40px } [type] { font-size: 80px }</style>`, `<p epub:type="a note">one</p><p>two</p>`)}), Options{})
	var got []float64
	for _, r := range textRuns(doc.Pages[0]) {
		got = append(got, r.Size)
	}
	if !slices.Equal(got, []float64{30, 12}) {
		t.Errorf("sizes = %v, want 30 and 12", got)
	}
}

func TestConvert_Links(t *testing.T) {
	doc := convert(t, chapters("", "", []string{
		xhtml("", `<p><a href="c1.xhtml#n%C3%A9">note</a> <a href="c1.xhtml">next</a> <a href="#here">here</a> <a href="missing.xhtml">missing</a> <a href="https://example.com/">out</a> <a href="c1.xhtml#nothing">lost</a> <a href="litho-book:1#x">forged</a></p><p id="here">below</p>`),
		xhtml("", `<p style="height: 100pt">two</p><p id="né">the note <a href="./c0.xhtml#here">back</a></p>`),
	}), Options{})
	var got []string
	for i, pg := range doc.Pages {
		for _, l := range pg.Links {
			if l.Dest == nil {
				got = append(got, fmt.Sprintf("%d %s", i+1, l.URI))
				continue
			}
			got = append(got, fmt.Sprintf("%d -> %d %v", i+1, l.Dest.Page, l.Dest.Y > 90))
		}
	}
	want := []string{"1 -> 2 true", "1 -> 2 false", "1 -> 1 false", "1 https://example.com/", "1 -> 2 false", "2 -> 1 false"}
	if !slices.Equal(got, want) {
		t.Errorf("links = %q, want %q", got, want)
	}
	if !warned(doc, warn.LinkUnresolved, "missing.xhtml") {
		t.Errorf("warnings = %v", doc.Warnings)
	}
}

func TestConvert_Outline(t *testing.T) {
	docs := []string{xhtml("", `<h1>H one</h1><h2>H below</h2>`), xhtml("", `<h1 id="t">H two</h1>`)}
	ncx := `<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/"><navMap><navPoint id="a"><navLabel><text>N one</text></navLabel><content src="c0.xhtml"/><navPoint id="b"><navLabel><text>N two</text></navLabel><content src="c1.xhtml#t"/></navPoint></navPoint></navMap></ncx>`
	nav := func(list string) string {
		return xhtml("", `<nav epub:type="landmarks"><ol><li><a href="c1.xhtml">Landmark</a></li></ol></nav><nav epub:type="toc"><h1>Contents</h1><ol>`+list+`</ol></nav>`)
	}
	for _, tc := range []struct {
		scenario, manifest string
		more               []file
		want               string
	}{
		{"headings without a table of contents", "", nil, "H one@1(H below@1) H two@2"},
		{"an NCX", item("toc.ncx"), []file{{"OPS/toc.ncx", ncx}}, "N one@1(N two@2)"},
		{
			"a navigation document ahead of the NCX", item("toc.ncx") + item("nav.xhtml", `properties="nav"`),
			[]file{{"OPS/toc.ncx", ncx}, {"OPS/nav.xhtml", nav(`<li><span>Part</span><ol><li><a href="c1.xhtml">V <i>two</i></a></li></ol></li><li><a href="c0.xhtml">V one</a></li>`)}},
			"Part@2(V two@2) V one@1",
		},
		{"a navigation document that names no page", item("toc.ncx") + item("nav.xhtml", `properties="nav"`), []file{{"OPS/toc.ncx", ncx}, {"OPS/nav.xhtml", nav(`<li><a href="gone.xhtml">Gone</a></li>`)}}, "N one@1(N two@2)"},
		{"an entry without a page", item("nav.xhtml", `properties="nav"`), []file{{"OPS/nav.xhtml", nav(`<li><a href="gone.xhtml">Gone</a></li><li><a href="c1.xhtml">Two</a></li>`)}}, "Two@2"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			doc := convert(t, chapters("", tc.manifest, docs, tc.more...), Options{})
			if got := outlineText(doc.Outline); got != tc.want {
				t.Errorf("outline = %s, want %s", got, tc.want)
			}
		})
	}
	if doc := convert(t, chapters("", item("toc.ncx"), docs, file{"OPS/toc.ncx", ncx}), Options{HTML: html.Options{OmitOutline: true}}); doc.Outline != nil {
		t.Errorf("OmitOutline: outline = %s", outlineText(doc.Outline))
	}
}

func TestConvert_Metadata(t *testing.T) {
	doc := convert(t, chapters(`<dc:title id="s">Sub</dc:title><dc:title id="m"> The
		Book </dc:title><meta refines="#m" property="title-type">main</meta><meta refines="#s" property="title-type">subtitle</meta>
		<dc:creator>Ann</dc:creator><dc:creator>Bob</dc:creator><dc:subject>Whales</dc:subject><dc:subject>Sea</dc:subject>
		<dc:description>&lt;p&gt;A &lt;b&gt;tale&lt;/b&gt;&lt;/p&gt;</dc:description><dc:language>en_GB</dc:language>`, "", []string{
		xhtml("", "one"),
		strings.Replace(xhtml("", "deux"), "<html ", `<html xml:lang="fr" `, 1),
	}), Options{})
	want := typeset.Metadata{Title: "The Book", Author: "Ann, Bob", Subject: "A tale", Keywords: "Whales, Sea", Lang: "en-GB"}
	if doc.Metadata != want {
		t.Errorf("metadata = %+v, want %+v", doc.Metadata, want)
	}
	if doc.Structure == nil || doc.Structure.Role != "Document" || len(doc.Structure.Kids) != 2 {
		t.Fatalf("structure = %+v, want a Document of two parts", doc.Structure)
	}
	for i, lang := range []string{"en-GB", "fr"} {
		if k := doc.Structure.Kids[i]; k.Role != "Part" || k.Lang != lang {
			t.Errorf("part %d: role %s, language %q, want Part and %q", i, k.Role, k.Lang, lang)
		}
	}
}

func TestConvert_Cover(t *testing.T) {
	red := file{"OPS/cover.png", pngOf(t, 20, 30, testColor)}
	cover := item("cover.png", `properties="cover-image"`)
	for _, tc := range []struct {
		scenario, metadata, manifest string
		docs                         []string
		// full reports a first page the picture fills.
		pages, pictures int
		full            bool
	}{
		{"a picture no document shows gets a page", "", cover, []string{xhtml("", "one")}, 2, 1, true},
		{"as EPUB 2 names it", `<meta name="cover" content="cover.png"/>`, item("cover.png"), []string{xhtml("", "one")}, 2, 1, true},
		{"a first document of the picture alone fills its page", "", cover, []string{xhtml("", `<div style="padding: 40px"><img src="cover.png" alt="Cover"/></div>`), xhtml("", "one")}, 2, 1, true},
		{"in an SVG wrapper", "", cover, []string{xhtml("", `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 20 30"><image width="20" height="30" xlink:href="cover.png"/></svg>`), xhtml("", "one")}, 2, 1, true},
		{"a title page that shows it is left as it is", "", cover, []string{xhtml("", `<p>Title</p><img src="cover.png" alt="Cover"/>`), xhtml("", "one")}, 2, 1, false},
		{"no cover", "", item("cover.png"), []string{xhtml("", "one")}, 1, 0, false},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			doc := convert(t, chapters("<dc:title>The Book</dc:title>"+tc.metadata, tc.manifest, tc.docs, red), Options{HTML: html.Options{PageWidth: 200, PageHeight: 300, MarginTop: 36, MarginRight: 36, MarginBottom: 36, MarginLeft: 36}})
			pictures := 0
			for _, pg := range doc.Pages {
				pictures += len(images(pg))
			}
			if len(doc.Pages) != tc.pages || pictures != tc.pictures {
				t.Fatalf("%d pages with %d pictures, want %d with %d", len(doc.Pages), pictures, tc.pages, tc.pictures)
			}
			full := false
			if im := images(doc.Pages[0]); len(im) == 1 {
				full = im[0].Rect.Height > 299 && im[0].Rect.Width > 199
			}
			if tc.full {
				// Its text is the one the book gives, else the title.
				alt := "The Book"
				if strings.Contains(tc.docs[0], `alt="Cover"`) {
					alt = "Cover"
				}
				if f := images(doc.Pages[0])[0].Parent; f == nil || f.Alt != alt {
					t.Errorf("the picture is tagged %+v, want the text %q", f, alt)
				}
			}
			if full != tc.full {
				t.Errorf("the picture fills the page: %v, want %v", full, tc.full)
			}
		})
	}
}

func TestConvert_PicturesFitThePage(t *testing.T) {
	big := file{"OPS/big.png", pngOf(t, 900, 3000, testColor)}
	for _, tc := range []struct {
		scenario, doc string
		w, h          float64
	}{
		{"a picture alone that asks to be as high as its box", xhtml(`<style>img { max-height: 100% }</style>`, `<div><img src="big.png" alt=""/></div>`), 64.8, 216},
		{"a picture in a text", xhtml("", `<p>one</p><img src="big.png" alt=""/>`), 68.4, 228},
		{"the size the book gives it", xhtml(`<style>img { max-height: 40pt }</style>`, `<p>one</p><img src="big.png" alt=""/>`), 12, 40},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			doc := convert(t, chapters("", item("big.png"), []string{xhtml("", "cover"), tc.doc}, big), Options{HTML: html.Options{PageWidth: 200, PageHeight: 300, MarginTop: 30, MarginRight: 30, MarginBottom: 30, MarginLeft: 30}})
			var im *typeset.Image
			for _, pg := range doc.Pages {
				if len(fragments(pg)) == 0 {
					t.Error("a blank page")
				}
				for _, i := range images(pg) {
					im = i
				}
			}
			if im == nil || max(im.Rect.Width-tc.w, tc.w-im.Rect.Width, im.Rect.Height-tc.h, tc.h-im.Rect.Height) > 0.5 {
				t.Errorf("the picture is at %+v, want %v by %v", im, tc.w, tc.h)
			}
		})
	}
}

func TestConvert_FixedLayout(t *testing.T) {
	fixed := `<meta property="rendition:layout">pre-paginated</meta>`
	for _, tc := range []struct {
		scenario, metadata, head string
		w, h                     float64
		warns                    bool
	}{
		{"the document's viewport", fixed, `<meta name="viewport" content="width=400, height=600"/>`, 300, 450, false},
		{"the book's viewport", fixed + `<meta property="rendition:viewport">width=800,height=400</meta>`, "", 600, 300, false},
		{"Kindle's name for it", `<meta name="fixed-layout" content="true"/>`, `<meta name="viewport" content="width=400px;height=600px"/>`, 300, 450, false},
		{"no viewport", fixed, "", 595.28, 841.89, true},
		{"a viewport no page is as large as", fixed, `<meta name="viewport" content="width=1e9, height=600"/>`, 595.28, 841.89, true},
		{"a text", "", `<meta name="viewport" content="width=400, height=600"/>`, 595.28, 841.89, false},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			doc := convert(t, chapters(tc.metadata, "", []string{xhtml(tc.head, `<div style="height: 550px">a</div>`)}), Options{HTML: html.Options{MarginTop: 36, PreferCSSPageSize: true}})
			if len(doc.Pages) != 1 {
				t.Fatalf("%d pages, want 1", len(doc.Pages))
			}
			if pg := doc.Pages[0]; max(pg.Width-tc.w, tc.w-pg.Width) > 0.1 || max(pg.Height-tc.h, tc.h-pg.Height) > 0.1 {
				t.Errorf("page of %v by %v, want %v by %v", pg.Width, pg.Height, tc.w, tc.h)
			}
			if got := warned(doc, warn.PageSetupUnsupported, "c0.xhtml"); got != tc.warns {
				t.Errorf("warned = %v, want %v: %v", got, tc.warns, doc.Warnings)
			}
		})
	}
	t.Run("scaled down to a paper of the caller", func(t *testing.T) {
		doc := convert(t, chapters(fixed, "", []string{xhtml(`<meta name="viewport" content="width=800, height=400"/>`, `<div style="height: 400px; background: #f00">a</div>`)}), Options{HTML: html.Options{PageWidth: 200, PageHeight: 300}})
		if pg := doc.Pages[0]; len(doc.Pages) != 1 || pg.Width != 300 || pg.Height != 200 {
			t.Errorf("%d pages of %v by %v, want one of 300 by 200", len(doc.Pages), pg.Width, pg.Height)
		}
	})
	t.Run("what passes the page is left out", func(t *testing.T) {
		doc := convert(t, chapters(fixed, "", []string{xhtml(`<meta name="viewport" content="width=400, height=600"/>`, `<div style="height: 590px">a</div><p id="b">past</p>`)}), Options{HTML: html.Options{PreferCSSPageSize: true}})
		if got := pageTexts(doc); !slices.Equal(got, []string{"a"}) || !warned(doc, warn.ContentUnsupported, "more than its page") {
			t.Errorf("pages %q, warnings %v", got, doc.Warnings)
		}
	})
}

func TestConvert_Bands(t *testing.T) {
	files := chapters("", "", []string{xhtml("", "one"), xhtml("", `two<div style="break-before: page">three</div>`), xhtml("", "four")})
	for _, tc := range []struct {
		scenario string
		bands    []html.Band
		want     []string
	}{
		{"the page and the page count of the book", []html.Band{{HTML: `<p><span class="pageNumber"></span>/<span class="totalPages"></span></p>`, CSS: `.pageNumber::before { content: counter(page) } .totalPages::before { content: counter(pages) }`, Footer: true}}, []string{"1 / 4 one", "2 / 4 two", "3 / 4 three", "4 / 4 four"}},
		{"the last page of the book", []html.Band{{HTML: `<p>end</p>`, Footer: true, Pages: models.LastPage()}}, []string{"one", "two", "three", "end four"}},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			doc := convert(t, files, Options{HTML: html.Options{MarginTop: 72, MarginBottom: 72, Bands: tc.bands}})
			if got := pageTexts(doc); !slices.Equal(got, tc.want) {
				t.Errorf("pages = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestConvert_BandsDrawnLate holds a book laid out once, its headers and
// footers drawn at the end, to the pages and the warnings of the book laid out
// twice.
func TestConvert_BandsDrawnLate(t *testing.T) {
	count := html.Band{HTML: `<p><span class="p"></span>/<span class="n"></span></p>`, CSS: `.p::before { content: counter(page) } .n::before { content: counter(pages) }`, Footer: true}
	docs := []string{
		xhtml(`<style>h1 { string-set: chapter content() } .run { position: running(head) } p { counter-increment: para }</style>`, `<h1 id="a">Loomings</h1><p class="run">See <a href="c1.xhtml">two</a></p><p>one</p><p style="break-before: page">next</p>`),
		xhtml("", "two"), "<<", xhtml("", `<div style="break-after: page">three</div><h1>four</h1>`),
	}
	for scenario, o := range map[string]html.Options{
		"a footer":                         {Bands: []html.Band{count}},
		"a footer over its margin":         {Bands: []html.Band{{HTML: `<div style="height: 200px">x</div>` + count.HTML, CSS: count.CSS, Footer: true}}},
		"on the pages the count selects":   {Bands: []html.Band{{HTML: `<p>end</p>`, Footer: true, Pages: models.LastPage()}, {HTML: `<p>even</p>`, Selects: func(page, pages int) bool { return page%2 == 0 && page < pages }}}},
		"a picture that does not read":     {Bands: []html.Band{{HTML: count.HTML + `<img src="data:image/png;base64,AAAA"/>`, CSS: count.CSS}}},
		"page-margin boxes":                {UserStylesheets: []string{`@page { @top-left { content: string(chapter) } @bottom-right { content: counter(page) " of " counter(pages) " at " counter(para) } } @page :first { @top-left { content: "first of " counter(pages) } }`}},
		"room the content of a band takes": {Bands: []html.Band{{HTML: count.HTML, CSS: count.CSS, Room: html.RoomContent}}},
		"a link in a band":                 {Bands: []html.Band{{HTML: count.HTML + `<a href="https://example.com">x</a>`, CSS: count.CSS}}},
		"running elements":                 {UserStylesheets: []string{`@page { @top-left { content: element(head) counter(pages) } }`}},
	} {
		t.Run(scenario, func(t *testing.T) {
			o.MarginTop, o.MarginBottom = 72, 72
			files := chapters("", "", docs)
			want := convert(t, files, Options{HTML: o, CountFirst: true})
			got := convert(t, files, Options{HTML: o})
			for i, pg := range want.Pages {
				if g, w := pageText(got.Pages[i]), pageText(pg); g != w {
					t.Errorf("page %d = %q, want %q", i+1, g, w)
				}
				if g, w := fmt.Sprintf("%+v", drawnAt(got.Pages[i])), fmt.Sprintf("%+v", drawnAt(pg)); g != w {
					t.Errorf("page %d draws at %s, want %s", i+1, g, w)
				}
				if g, w := len(got.Pages[i].Links), len(pg.Links); g != w {
					t.Errorf("page %d has %d links, want %d", i+1, g, w)
				}
			}
			slices.SortFunc(got.Warnings, byMessage)
			slices.SortFunc(want.Warnings, byMessage)
			if !slices.Equal(got.Warnings, want.Warnings) {
				t.Errorf("warnings = %v, want %v", got.Warnings, want.Warnings)
			}
		})
	}
}

// drawnAt returns the groups of the page pg that move what they hold.
func drawnAt(pg *typeset.Page) []typeset.Matrix {
	var out []typeset.Matrix
	for _, f := range fragments(pg) {
		if g, ok := f.(*typeset.Group); ok && g.Late == nil {
			out = append(out, g.Transform)
		}
	}
	return out
}

func byMessage(a, b typeset.Warning) int { return strings.Compare(a.Message, b.Message) }

func TestConvert_SidesFollowThePagesOfTheBook(t *testing.T) {
	sides := `<style>@page :left { background: #f00 }</style>`
	doc := convert(t, chapters("", "", []string{xhtml(sides, "one"), xhtml(sides, "two"), xhtml(sides, "three")}), Options{})
	var got []bool
	for _, pg := range doc.Pages {
		got = append(got, slices.ContainsFunc(fragments(pg), func(f typeset.Fragment) bool { _, ok := f.(*typeset.Path); return ok }))
	}
	if want := []bool{false, true, false}; !slices.Equal(got, want) {
		t.Errorf("left pages = %v, want %v", got, want)
	}
}

func TestConvert_PageMargins(t *testing.T) {
	book := chapters("", "", []string{xhtml(`<style>@page { margin: 0 !important } body { margin: 0 }</style>`, "one")})
	for _, tc := range []struct {
		scenario string
		sheets   []string
		want     float64
	}{
		{"those of the options, whatever the book asks", nil, 50},
		{"those of a style sheet of the caller", []string{"@page { margin-left: 20pt }"}, 20},
		{"those of the options, whatever else a style sheet of the caller sets", []string{"@page { size: A5 }"}, 50},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			doc := convert(t, book, Options{HTML: html.Options{MarginLeft: 50, PreferCSSPageSize: true, UserStylesheets: tc.sheets}})
			g, ok := fragments(doc.Pages[0])[0].(*typeset.Group)
			if !ok || g.Transform.E < tc.want-0.1 || g.Transform.E > tc.want+0.1 {
				t.Errorf("page area %+v, want it at %v", g, tc.want)
			}
		})
	}
}

// obfuscated returns the font data with its first n bytes changed by key.
func obfuscated(data, key []byte, n int) string {
	out := bytes.Clone(data)
	for i := range min(n, len(out)) {
		out[i] ^= key[i%len(key)]
	}
	return string(out)
}

func encryption(algorithm, uri string) file {
	return file{encryptionPath, `<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#"><enc:EncryptedData><enc:EncryptionMethod Algorithm="` + algorithm + `"/><enc:CipherData><enc:CipherReference URI="` + uri + `"/></enc:CipherData></enc:EncryptedData></encryption>`}
}

func TestConvert_EmbeddedFonts(t *testing.T) {
	face := testFace("Book Face")
	sum := sha1.Sum([]byte("urn:uuid:01234567-89ab-cdef-0123-456789abcdef")) //nolint:gosec // see the import
	uuid := []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}
	ch := xhtml(`<style>@font-face { font-family: B; src: url(fonts/b.ttf) } p { font-family: B }</style>`, "<p>one</p>")
	for _, tc := range []struct {
		scenario string
		more     []file
	}{
		{"as it is", []file{{"OPS/fonts/b.ttf", string(face)}}},
		{"obfuscated as EPUB does", []file{encryption(idpfObfuscation, "OPS/fonts/b.ttf"), {"OPS/fonts/b.ttf", obfuscated(face, sum[:], 1040)}}},
		{"obfuscated as Adobe does", []file{encryption(adobeObfuscation, "OPS/fonts/b.ttf"), {"OPS/fonts/b.ttf", obfuscated(face, uuid, 1024)}}},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			doc := convert(t, chapters("", item("fonts/b.ttf"), []string{ch, ch}, tc.more...), Options{})
			a, b := textRuns(doc.Pages[0])[0].Face, textRuns(doc.Pages[1])[0].Face
			if !bytes.Equal(a.Program, face) {
				t.Errorf("the text is not drawn in the font of the book: %v", doc.Warnings)
			}
			if a != b {
				t.Error("two documents read the font twice")
			}
		})
	}
}

func TestConvert_RefusesProtectedBooks(t *testing.T) {
	one := []string{xhtml("", "one")}
	for _, tc := range []struct {
		scenario string
		file     file
	}{
		{"an encrypted chapter", encryption("http://www.w3.org/2001/04/xmlenc#aes256-cbc", "OPS/c0.xhtml")},
		{"a chapter under the name of an obfuscation", encryption(idpfObfuscation, "OPS/c0.xhtml")},
		{"a font under another algorithm", encryption("http://www.w3.org/2001/04/xmlenc#aes128-cbc", "OPS/b.ttf")},
		{"rights", file{rightsPath, "<rights/>"}},
		{"rights in another case", file{"meta-inf/Rights.xml", "<rights/>"}},
		{"Apple's", file{sinfPath, "<sinf/>"}},
		{"Readium LCP's", file{licensePath, "{}"}},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			_, err := Convert(t.Context(), bytes.NewReader(zipped(t, chapters("", "", one, tc.file))), testFonts(t), Options{})
			if !errors.Is(err, office.ErrEncrypted) || !strings.Contains(fmt.Sprint(err), "copy-protected") {
				t.Errorf("err = %v, want office.ErrEncrypted", err)
			}
		})
	}
	// An encryption.xml that covers nothing protects nothing.
	convert(t, chapters("", "", one, file{encryptionPath, "<encryption/>"}), Options{})
}

func TestConvert_WarnsOfWhatDoesNotPrint(t *testing.T) {
	doc := convert(t, []file{
		{containerPath, container},
		{"OPS/book.opf", opf("", item("a.xhtml", `media-overlay="o"`), `<spine><itemref idref="a.xhtml"/></spine>`)},
		{"OPS/a.xhtml", xhtml(`<script>document.write("no")</script>`, `<p>one</p><audio src="a.mp3" controls=""/><video src="a.mp4"/>`)},
	}, Options{})
	if got := pageText(doc.Pages[0]); got != "one" {
		t.Errorf("page = %q", got)
	}
	for _, w := range []struct {
		code warn.Code
		part string
	}{{warn.ScriptNotRun, "script"}, {warn.ContentUnsupported, "narration"}, {warn.ContentUnsupported, "audio"}, {warn.ContentUnsupported, "video"}} {
		if !warned(doc, w.code, w.part) {
			t.Errorf("no warning of the %s in %v", w.part, doc.Warnings)
		}
	}
}

// countingSink counts the pages it takes and the most held at once.
type countingSink struct {
	pages int
	mem   *limits.Budget
	held  []int64
	fail  error
}

func (s *countingSink) Page(context.Context, *typeset.Page) error {
	s.pages++
	s.held = append(s.held, s.mem.Held())
	return s.fail
}

func (*countingSink) Expect(int) {}

func (*countingSink) Elements(context.Context, int64) (bool, error) { return true, nil }

func TestConvert_HoldsOneDocumentAtATime(t *testing.T) {
	ch := xhtml("", "<p>"+strings.Repeat("words of a chapter ", 400)+"</p>")
	docs := make([]string, 40)
	for i := range docs {
		docs[i] = ch
	}
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 30})
	defer done()
	sink := &countingSink{mem: mem}
	doc, err := Convert(ctx, bytes.NewReader(zipped(t, chapters("", "", docs))), testFonts(t), Options{Sink: sink})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Pages) != 0 || sink.pages < 40 {
		t.Fatalf("%d pages kept, %d handed over", len(doc.Pages), sink.pages)
	}
	first, last := sink.held[0], sink.held[len(sink.held)-1]
	if last > 2*first {
		t.Errorf("the budget holds %d bytes at the last page and %d at the first: a document is not given back", last, first)
	}
	// A sink's error ends the conversion.
	sink.fail = errors.New("full")
	if _, err := Convert(ctx, bytes.NewReader(zipped(t, chapters("", "", docs))), testFonts(t), Options{Sink: sink}); !errors.Is(err, sink.fail) {
		t.Errorf("err = %v, want the sink's", err)
	}
}

func TestConvert_IsDeterministic(t *testing.T) {
	files := chapters("", item("toc.ncx"), []string{
		xhtml(`<style>@font-face { font-family: B; src: url(b.ttf) } p { font-family: B }</style>`, `<p id="a">one</p><p id="b"><a href="c1.xhtml#z">two</a></p>`),
		xhtml("", `<p id="z">three</p>`),
	}, file{"OPS/b.ttf", string(testFace("Book Face"))}, file{"extra.opf", "<package/>"})
	a, b := convert(t, files, Options{}), convert(t, files, Options{})
	if fmt.Sprint(pageTexts(a), outlineText(a.Outline), a.Warnings) != fmt.Sprint(pageTexts(b), outlineText(b.Outline), b.Warnings) {
		t.Error("two conversions of one book differ")
	}
}
