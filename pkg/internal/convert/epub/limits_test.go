package epub

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

func TestConvert_Errors(t *testing.T) {
	one := chapters("", "", []string{xhtml("", "one")})
	deep := strings.Repeat("<div>", maxXMLDepth+1) + strings.Repeat("</div>", maxXMLDepth+1)
	many := strings.Repeat("<i/>", maxXMLElements+1)
	for _, tc := range []struct {
		scenario string
		data     []byte
		opts     Options
		want     error
	}{
		{"no zip archive", []byte("not a book"), Options{}, office.ErrMalformed},
		{"no package document", zipped(t, []file{{"a.txt", "a"}}), Options{}, office.ErrMalformed},
		{"no spine", zipped(t, []file{{containerPath, container}, {"OPS/book.opf", opf("", "", "")}}), Options{}, office.ErrMalformed},
		{"a package document that is not XML", zipped(t, []file{{containerPath, container}, {"OPS/book.opf", "<<"}}), Options{}, office.ErrMalformed},
		{"past the input cap", zipped(t, one), Options{MaxInputBytes: 100}, limits.ErrInputTooLarge},
		{"past the parsed cap", zipped(t, one), Options{MaxParsedBytes: 100}, limits.ErrInputTooLarge},
		{"past the page cap", zipped(t, chapters("", "", []string{xhtml("", "one"), xhtml("", "two")})), Options{HTML: html.Options{MaxPages: 1}}, limits.ErrTooManyPages},
		{"elements nested too deep", zipped(t, chapters("", "", []string{xhtml("", deep)})), Options{}, limits.ErrInputTooLarge},
		{"too many elements", zipped(t, chapters("", "", []string{xhtml("", many)})), Options{}, limits.ErrInputTooLarge},
		{"a package document that inflates past its cap", zipBomb(t, []file{{containerPath, container}}, "OPS/book.opf", maxDocumentBytes+1<<20, 1<<14), Options{}, limits.ErrInputTooLarge},
		{"a package document compressed past the ratio", zipBomb(t, []file{{containerPath, container}}, "OPS/book.opf", 4<<20, 0), Options{}, limits.ErrInputTooLarge},
		{"a chapter that inflates past its cap", zipBomb(t, []file{{containerPath, container}, {"OPS/book.opf", opf("", item("a.xhtml"), `<spine><itemref idref="a.xhtml"/></spine>`)}}, "OPS/a.xhtml", maxDocumentBytes+1<<20, 1<<14), Options{}, limits.ErrInputTooLarge},
		{"no resources of the caller", zipped(t, one), Options{HTML: html.Options{BaseURL: "https://example.com"}}, typeset.ErrInvalidOptions},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			_, err := Convert(t.Context(), bytes.NewReader(tc.data), testFonts(t), tc.opts)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
	t.Run("a context that ended", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Convert(ctx, bytes.NewReader(zipped(t, one)), testFonts(t), Options{}); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestReadManifest_Caps(t *testing.T) {
	var items strings.Builder
	for i := range maxManifest + 1 {
		fmt.Fprintf(&items, `<item id="%d"/>`, i)
	}
	root, err := parseXML(t.Context(), []byte(opf("", items.String(), "")), false)
	if err != nil {
		t.Fatal(err)
	}
	b := &book{pkg: &bookPackage{}}
	if _, err := b.readManifest(rootOf(root), "a.opf"); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("err = %v, want limits.ErrInputTooLarge", err)
	}
}

func TestReadSpine_Caps(t *testing.T) {
	items := map[string]manifestItem{"loop": {path: "x.pdf", mediaType: "application/pdf", fallback: "loop"}}
	var refs strings.Builder
	for i := range maxSpine + 1 {
		id := fmt.Sprint(i)
		items[id] = manifestItem{id: id, path: id}
		refs.WriteString(`<itemref idref="` + id + `"/>`)
	}
	read := func(refs string) error {
		root, err := parseXML(t.Context(), []byte(opf("", "", "<spine>"+refs+"</spine>")), false)
		if err != nil {
			t.Fatal(err)
		}
		return (&book{}).readSpine(rootOf(root), items, false)
	}
	if err := read(refs.String()); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("err = %v, want limits.ErrInputTooLarge", err)
	}
	// Items that fall back to each other end the search.
	if err := read(`<itemref idref="loop"/>`); err != nil {
		t.Errorf("a loop of fallbacks: %v", err)
	}
}

func TestTableOfContents_Caps(t *testing.T) {
	const n = maxTOCDepth + 20
	nest := func(open, end string) string { return strings.Repeat(open, n) + strings.Repeat(end, n) }
	for _, tc := range []struct{ name, manifest, data string }{
		{"nav.xhtml", item("nav.xhtml", `properties="nav"`), xhtml("", `<nav epub:type="toc"><ol>`+nest(`<li><a href="c0.xhtml">x</a><ol>`, `</ol></li>`)+`</ol></nav>`)},
		{"toc.ncx", item("toc.ncx"), `<ncx><navMap>` + nest(`<navPoint><navLabel><text>x</text></navLabel><content src="c0.xhtml"/>`, `</navPoint>`) + `</navMap></ncx>`},
	} {
		doc := convert(t, chapters("", tc.manifest, []string{xhtml("", "one")}, file{"OPS/" + tc.name, tc.data}), Options{})
		depth, count := 0, 0
		var walk func([]typeset.Outline, int)
		walk = func(es []typeset.Outline, d int) {
			for _, e := range es {
				depth, count = max(depth, d), count+1
				walk(e.Kids, d+1)
			}
		}
		walk(doc.Outline, 1)
		if depth > maxTOCDepth || count != n {
			t.Errorf("%s: %d levels of %d entries, want at most %d of %d", tc.name, depth, count, maxTOCDepth, n)
		}
	}

	doc := convert(t, chapters("", item("nav.xhtml", `properties="nav"`), []string{xhtml("", "one")}, file{"OPS/nav.xhtml", xhtml("", `<nav epub:type="toc"><ol>`+strings.Repeat(`<li><a href="c0.xhtml">x</a></li>`, maxTOCEntries+5)+`</ol></nav>`)}), Options{})
	if len(doc.Outline) != maxTOCEntries || !warned(doc, warn.LimitReached, "table of contents") {
		t.Errorf("%d entries, warnings %v", len(doc.Outline), doc.Warnings)
	}
}

func TestWarnings_Caps(t *testing.T) {
	var l warnings
	for i := range maxWarnings + 10 {
		l.note(warn.CSSInvalid, warn.Omitted, "%d", i)
		l.note(warn.CSSInvalid, warn.Omitted, "%d", i)
	}
	if len(l.list) != maxWarnings+1 || l.list[maxWarnings].Code != warn.LimitReached {
		t.Errorf("%d warnings, the last %v", len(l.list), l.list[len(l.list)-1])
	}
}

func TestOpen_ObfuscatedFontCap(t *testing.T) {
	data := zipBomb(t, nil, "b.ttf", maxFontBytes+1<<20, 1<<14)
	src, err := office.ReadSource(t.Context(), bytes.NewReader(data), office.SourceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	p, err := openPackage(src, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.keys["b.ttf"] = obfuscation{key: []byte{1}, n: 10}
	if _, err := p.Open("b.ttf"); !errors.Is(err, limits.ErrInputTooLarge) || !strings.Contains(err.Error(), "a font of more") {
		t.Errorf("err = %v, want limits.ErrInputTooLarge", err)
	}
}

func TestEntry_Read(t *testing.T) {
	src, err := office.ReadSource(t.Context(), bytes.NewReader(zipped(t, []file{{"a", "abc"}, {"b", "def"}})), office.SourceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	p, err := openPackage(src, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The entries of a package share what it may inflate to.
	p.read = office.MaxPackageBytes - 4
	if data, err := p.document("a"); err != nil || string(data) != "abc" {
		t.Errorf("the first entry: %q, %v", data, err)
	}
	if data, err := p.document("b"); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("an entry past the package's cap: %q, %v", data, err)
	}
}

func TestParseXML_Caps(t *testing.T) {
	if _, err := parseXML(t.Context(), []byte("<a>"+strings.Repeat("<i/>", maxXMLElements)+"</a>"), false); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("elements: err = %v, want limits.ErrInputTooLarge", err)
	}
	if _, err := parseXML(t.Context(), []byte(strings.Repeat("<i>", maxXMLDepth+1)), false); !errors.Is(err, limits.ErrInputTooLarge) {
		t.Errorf("depth: err = %v, want limits.ErrInputTooLarge", err)
	}
	// No entity of a DOCTYPE expands.
	doc, err := parseXML(t.Context(), []byte(`<!DOCTYPE a [<!ENTITY b "bbbb"><!ENTITY c SYSTEM "file:///etc/hosts">]><a>&b;&c;</a>`), false)
	if err != nil || textOf(doc) != "&b;&c;" {
		t.Errorf("entities: %q, %v", textOf(doc), err)
	}
}

func TestLanguageTag(t *testing.T) {
	for in, want := range map[string]string{
		"en": "en", "en_US": "en-US", "de-1996": "de-1996", "zh-Hant-TW": "zh-Hant-TW", "sl-1a1b": "sl-1a1b",
		"und": "", "": "", "English language": "", "12": "", "en-": "", "en-é": "", "abcdefghi": "", strings.Repeat("en-", 40) + "en": "",
	} {
		if got := languageTag(in); got != want {
			t.Errorf("languageTag(%q) = %q, want %q", in, got, want)
		}
	}
}
