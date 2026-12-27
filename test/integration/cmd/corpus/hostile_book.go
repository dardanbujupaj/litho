package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"strings"
)

// The files of the base book the hostile books change.
const (
	bookPackagePart = "OPS/book.opf"
	bookChapter     = "OPS/chapter.xhtml"
)

// bookSpineFlood passes the 16,384 documents a spine may have, with as many
// items naming one file.
const bookSpineFlood = 20_000

// bookHostile returns the hostile books.
func bookHostile() []hostileDoc {
	return append([]hostileDoc{
		{"zip-empty", func(map[string][]byte) ([]byte, error) { return nil, nil }},
		{"zip-not-zip", func(map[string][]byte) ([]byte, error) {
			return bytes.Repeat([]byte("This is not a zip archive.\n"), 64), nil
		}},
		{"zip-truncated", func(base map[string][]byte) ([]byte, error) {
			data, err := zipPackage(base)
			return data[:len(data)/2], err
		}},
		{"zip-bad-crc", rawEdited(nil, func(e []rawEntry) ([]rawEntry, error) {
			i, err := entryNamed(e, bookChapter)
			e[i].d.crc ^= 1
			return e, err
		})},
		{"zip-path-names", rawEdited(nil, func(e []rawEntry) ([]rawEntry, error) {
			d, err := deflateBytes([]byte("<x/>"))
			for _, n := range []string{"../escape.xhtml", "/absolute.xhtml", `..\windows.xhtml`, "C:/drive.xhtml", "OPS/../../up.xhtml", "nul\x00byte.xhtml"} {
				e = append(e, rawEntry{name: n, method: zip.Deflate, d: d})
			}
			return e, err
		})},
		{"zip-entry-flood", edited(func(parts map[string][]byte) error {
			for i := range entryFlood {
				parts[fmt.Sprintf("OPS/f%d.txt", i)] = nil
			}
			return nil
		})},
		{"deflate-bomb", func(base map[string][]byte) ([]byte, error) { return bomb(base, bookChapter, 0) }},
		{"deflate-bomb-lying", func(base map[string][]byte) ([]byte, error) { return bomb(base, bookChapter, 1024) }},
		{"deflate-bomb-package", func(base map[string][]byte) ([]byte, error) { return bomb(base, bookPackagePart, 0) }},
		{"overlap-bomb", func(base map[string][]byte) ([]byte, error) {
			parts := cloneParts(base)
			names := make([]string, overlapCount)
			var body strings.Builder
			for i := range names {
				names[i] = fmt.Sprintf("OPS/overlap%d.png", i)
				fmt.Fprintf(&body, `<img src="overlap%d.png" alt=""/>`, i)
			}
			setChapter(parts, body.String())
			shared, err := deflate(func(w io.Writer) error {
				if _, err := w.Write(pixelPNG()); err != nil {
					return err
				}
				return repeatTo(w, 0, overlapBytes)
			})
			if err != nil {
				return nil, err
			}
			return overlapZip(parts, shared, names)
		}},
		{"encrypted-chapter", edited(func(parts map[string][]byte) error {
			parts["META-INF/encryption.xml"] = []byte(`<?xml version="1.0"?><encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#"><enc:EncryptedData><enc:EncryptionMethod Algorithm="http://www.w3.org/2001/04/xmlenc#aes128-cbc"/><enc:CipherData><enc:CipherReference URI="` + bookChapter + `"/></enc:CipherData></enc:EncryptedData></encryption>`)
			parts[bookChapter] = mutated(bytes.Repeat([]byte{0xA5}, 512), 0)
			return nil
		})},
		{"encrypted-license", edited(func(parts map[string][]byte) error {
			parts["META-INF/license.lcpl"] = []byte(`{"id": "hostile", "encryption": {"profile": "http://readium.org/lcp/basic-profile"}}`)
			return nil
		})},
		{"no-package-document", edited(func(parts map[string][]byte) error {
			delete(parts, bookPackagePart)
			return nil
		})},
		{"no-chapter", edited(func(parts map[string][]byte) error {
			delete(parts, bookChapter)
			return nil
		})},
		{"spine-flood", edited(func(parts map[string][]byte) error {
			var items, refs strings.Builder
			for i := range bookSpineFlood {
				fmt.Fprintf(&items, `<item id="f%d" href="chapter.xhtml" media-type="application/xhtml+xml"/>`, i)
				fmt.Fprintf(&refs, `<itemref idref="f%d"/>`, i)
			}
			setPackage(parts, items.String(), refs.String())
			setChapter(parts, "<p>"+hostileMarker+"</p>")
			return nil
		})},
		{"fallback-cycle", edited(func(parts map[string][]byte) error {
			setPackage(parts, `<item id="a" href="a.pdf" media-type="application/pdf" fallback="b"/><item id="b" href="b.pdf" media-type="application/pdf" fallback="a"/>`, `<itemref idref="a"/>`)
			setChapter(parts, "<p>"+hostileMarker+"</p>")
			return nil
		})},
		{"toc-deep", edited(func(parts map[string][]byte) error {
			parts["OPS/nav.xhtml"] = []byte(`<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><body><nav epub:type="toc">` +
				strings.Repeat(`<ol><li><a href="chapter.xhtml">Deeper</a>`, structureNesting) + strings.Repeat(`</li></ol>`, structureNesting) + `</nav></body></html>`)
			return nil
		})},
		{"css-import-cycle", edited(func(parts map[string][]byte) error {
			parts["OPS/a.css"] = []byte(`@import "b.css"; p { color: #024 }`)
			parts["OPS/b.css"] = []byte(`@import "a.css"; @import "b.css"; p { margin: 0 }`)
			setChapter(parts, `<style>@import "a.css";</style><p>`+hostileMarker+`</p>`)
			return nil
		})},
		{"svg-cycle", edited(func(parts map[string][]byte) error {
			parts["OPS/loop.svg"] = []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 9 9"><g id="a"><use xlink:href="#b"/><image href="loop.svg" width="9" height="9"/></g><g id="b"><use xlink:href="#a"/></g></svg>`)
			setChapter(parts, `<p>`+hostileMarker+`</p><p><img src="loop.svg" alt="A drawing that holds itself" width="90"/></p>`)
			return nil
		})},
		{"image-pixel-bombs", edited(func(parts map[string][]byte) error {
			parts["OPS/huge.png"], parts["OPS/huge.jpeg"] = pngImage(100_000, 100_000, 4), jpegImage(65_500, 65_500)
			parts["OPS/huge.gif"], parts["OPS/tall.png"] = gifImage(65_535, 65_535), pngImage(1, 1<<31-1, 4)
			setChapter(parts, `<p>`+hostileMarker+`</p><p><img src="huge.png" alt=""/><img src="huge.jpeg" alt=""/><img src="huge.gif" alt=""/><img src="tall.png" alt=""/></p>`)
			return nil
		})},
		{"remote-resources", edited(func(parts map[string][]byte) error {
			setChapter(parts, `<link rel="stylesheet" href="http://127.0.0.1:9/hostile.css"/><style>@import "https://127.0.0.1:9/more.css"; @font-face { font-family: far; src: url(http://127.0.0.1:9/far.woff2) } p { font-family: far; background: url(http://127.0.0.1:9/back.png) }</style>`+
				`<p>`+hostileMarker+`</p><p><img src="http://127.0.0.1:9/hostile.png" alt=""/><img src="//127.0.0.1:9/hostile.png" alt=""/></p><iframe src="http://127.0.0.1:9/frame.html"></iframe><object data="http://127.0.0.1:9/hostile.svg"></object>`)
			return nil
		})},
		{"outside-paths", edited(func(parts map[string][]byte) error {
			setPackage(parts, `<item id="out" href="../../../../../../../../etc/passwd" media-type="application/xhtml+xml"/><item id="file" href="file:///etc/passwd" media-type="application/xhtml+xml"/>`, `<itemref idref="out"/><itemref idref="file"/>`)
			setChapter(parts, `<p>`+hostileMarker+`</p><p><img src="../../../../../../../../etc/passwd" alt=""/><img src="file:///etc/passwd" alt=""/></p><object data="file:///etc/passwd" type="text/plain"></object><iframe src="../../../../../../../../etc/passwd"></iframe>`)
			return nil
		})},
		{"script", edited(func(parts map[string][]byte) error {
			setChapter(parts, `<p>`+hostileMarker+`</p><script>document.write("Script ran"); while (true) {}</script><p onclick="alert(1)"><a href="javascript:alert(1)">A script behind a link</a></p>`)
			return nil
		})},
		{"xml-billion-laughs", edited(func(parts map[string][]byte) error {
			var d strings.Builder
			d.WriteString(`<!DOCTYPE html [<!ENTITY l0 "lol">`)
			for i := 1; i <= 9; i++ {
				fmt.Fprintf(&d, `<!ENTITY l%d "%s">`, i, strings.Repeat(fmt.Sprintf("&l%d;", i-1), 10))
			}
			setChapter(parts, "<p>&l9;</p>")
			parts[bookChapter] = append([]byte(d.String()+`]>`), parts[bookChapter]...)
			return nil
		})},
		{"xml-external-entity", edited(func(parts map[string][]byte) error {
			setChapter(parts, "<p>&xxe;</p>")
			parts[bookChapter] = append([]byte(`<!DOCTYPE html [<!ENTITY xxe SYSTEM "file:///etc/passwd">]>`), parts[bookChapter]...)
			return nil
		})},
		{"xml-deep-nesting", edited(func(parts map[string][]byte) error {
			setChapter(parts, strings.Repeat("<div>", structureNesting)+strings.Repeat("</div>", structureNesting))
			return nil
		})},
		{"xml-unclosed", edited(func(parts map[string][]byte) error {
			setChapter(parts, "<p>"+hostileMarker+"</p><table><tr><td>A cell")
			parts[bookChapter] = parts[bookChapter][:bytes.LastIndex(parts[bookChapter], []byte("</body>"))]
			return nil
		})},
		{"long-word", edited(func(parts map[string][]byte) error {
			setChapter(parts, "<p>"+strings.Repeat("a", longWord/10)+"</p>")
			return nil
		})},
	}, fuzzed(bookChapter)...)
}

// setChapter makes content the body of the base book's chapter.
func setChapter(parts map[string][]byte, content string) {
	parts[bookChapter] = []byte(`<html xmlns="http://www.w3.org/1999/xhtml" lang="en"><head><title>Hostile</title></head><body>` + content + `</body></html>`)
}

// setPackage adds items to the manifest of the base book, and refs to its
// spine.
func setPackage(parts map[string][]byte, items, refs string) {
	xml := strings.Replace(string(parts[bookPackagePart]), "</manifest>", items+"</manifest>", 1)
	parts[bookPackagePart] = []byte(strings.Replace(xml, "</spine>", refs+"</spine>", 1))
}
