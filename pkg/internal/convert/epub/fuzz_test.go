package epub

import (
	"bytes"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// checkBook converts data and checks what every book the converter returns
// holds: pages within the cap, and links and bookmarks that land on one.
func checkBook(t *testing.T, data []byte) {
	t.Helper()
	ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	doc, err := Convert(ctx, bytes.NewReader(data), testFonts(t), Options{HTML: html.Options{MaxPages: 32}, MaxInputBytes: 1 << 20})
	if err != nil {
		return
	}
	if len(doc.Pages) == 0 || len(doc.Pages) > 32 {
		t.Fatalf("%d pages", len(doc.Pages))
	}
	for _, pg := range doc.Pages {
		for _, l := range pg.Links {
			if l.Dest != nil && (l.Dest.Page < 1 || l.Dest.Page > len(doc.Pages)) {
				t.Fatalf("a link to page %d of %d", l.Dest.Page, len(doc.Pages))
			}
		}
	}
	for _, o := range doc.Outline {
		if o.Dest.Page < 1 || o.Dest.Page > len(doc.Pages) {
			t.Fatalf("a bookmark to page %d of %d", o.Dest.Page, len(doc.Pages))
		}
	}
}

func FuzzConvert(f *testing.F) {
	book := zipped(f, chapters("", "", []string{xhtml("", "one")}))
	f.Add(book)
	f.Add(book[:len(book)/2])
	f.Add([]byte("PK\x05\x06"))
	f.Fuzz(checkBook)
}

// FuzzBook fuzzes the files of a book, which the checksums of an archive
// keep a mutation of its bytes from reaching.
func FuzzBook(f *testing.F) {
	manifest := item("a.xhtml", `media-overlay="o"`) + item("b.xhtml") + item("toc.ncx") + item("nav.xhtml", `properties="nav"`) + item("c.png", `properties="cover-image"`)
	spine := `<spine toc="toc.ncx"><itemref idref="a.xhtml"/><itemref idref="b.xhtml" linear="no" properties="rendition:layout-pre-paginated"/></spine><guide><reference type="cover" href="a.xhtml"/></guide>`
	f.Add(opf(`<dc:title id="t">T</dc:title><meta refines="#t" property="title-type">main</meta><meta property="rendition:viewport">width=100,height=200</meta><dc:language>en</dc:language>`, manifest, spine),
		xhtml(`<link rel="stylesheet" href="s.css"/>`, `<p id="x"><a href="b.xhtml#y">b</a><a href="#x">x</a><br/><epub:switch><epub:default>d</epub:default></epub:switch></p>`),
		`<?xml-stylesheet href="s.css"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 20"><a href="a.xhtml#x"><rect id="y" width="5" height="5"/></a></svg>`,
		`<ncx><navMap><navPoint><navLabel><text>N</text></navLabel><content src="b.xhtml#y"/><navPoint/></navPoint></navMap></ncx>`,
		xhtml("", `<nav epub:type="toc"><ol><li><a href="a.xhtml">A</a><ol><li><span>B</span></li></ol></li></ol></nav>`),
		encryption(idpfObfuscation, "OPS/f.ttf").data)
	f.Add("<package>", "<p>&bogus;<b/", "<html/>", "<ncx/>", "", "<encryption/>")
	f.Fuzz(func(t *testing.T, book, a, b, ncx, nav, enc string) {
		checkBook(t, zipped(t, []file{
			{containerPath, container},
			{encryptionPath, enc},
			{"OPS/book.opf", book},
			{"OPS/a.xhtml", a},
			{"OPS/b.xhtml", b},
			{"OPS/toc.ncx", ncx},
			{"OPS/nav.xhtml", nav},
			{"OPS/s.css", "p { color: red; writing-mode: vertical-rl }"},
			{"OPS/c.png", pngOf(t, 2, 3, testColor)},
			{"OPS/f.ttf", string(testFace("F"))},
		}))
	})
}
