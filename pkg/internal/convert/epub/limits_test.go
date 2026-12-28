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
	"github.com/gotenberg/litho/pkg/models"
)

func TestConvert_Errors(t *testing.T) {
	one := chapters("", "", []string{xhtml("", "one")})
	deep := strings.Repeat("<div>", maxXMLDepth+1) + strings.Repeat("</div>", maxXMLDepth+1)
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
		{"no resources of the caller", zipped(t, one), Options{HTML: html.Options{BaseURL: "https://example.com"}}, typeset.ErrInvalidOptions},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			_, err := Convert(t.Context(), bytes.NewReader(tc.data), testFonts(t), tc.opts)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
	// Past the memory budget, whatever part passes it, the error names the
	// field that raises it.
	big := strings.Repeat("<i/>", 40_000)
	for scenario, data := range map[string][]byte{
		"a chapter of many elements":           zipped(t, chapters("", "", []string{xhtml("", big)})),
		"a manifest of many items":             zipped(t, chapters("", strings.Repeat(item("c0.xhtml"), 40_000), []string{xhtml("", "one")})),
		"a table of contents of many entries":  zipped(t, chapters("", item("nav.xhtml", `properties="nav"`), []string{xhtml("", "one")}, file{"OPS/nav.xhtml", xhtml("", `<nav epub:type="toc"><ol>`+strings.Repeat(`<li><a href="c0.xhtml">x</a></li>`, 20_000)+`</ol></nav>`)})),
		"a package document that inflates far": zipBomb(t, []file{{containerPath, container}}, "OPS/book.opf", 32<<20, 1<<14),
		"a chapter that inflates far":          zipBomb(t, []file{{containerPath, container}, {"OPS/book.opf", opf("", item("a.xhtml"), `<spine><itemref idref="a.xhtml"/></spine>`)}}, "OPS/a.xhtml", 32<<20, 1<<14),
	} {
		t.Run(scenario, func(t *testing.T) {
			ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 8 << 20})
			defer done()
			if _, err := Convert(ctx, bytes.NewReader(data), testFonts(t), Options{}); err == nil || limits.Field(mem.Err()) != "MaxConvertMemoryBytes" {
				t.Errorf("err = %v, budget %v, want MaxConvertMemoryBytes named", err, mem.Err())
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

func TestReadSpine_Fallbacks(t *testing.T) {
	items := map[string]manifestItem{
		"loop": {path: "x.pdf", mediaType: "application/pdf", fallback: "pool"},
		"pool": {path: "y.pdf", mediaType: "application/pdf", fallback: "loop"},
		"last": {path: "last.xhtml"},
	}
	const n = 60
	for i := range n {
		next := fmt.Sprint(i + 1)
		if i == n-1 {
			next = "last"
		}
		items[fmt.Sprint(i)] = manifestItem{path: fmt.Sprintf("%d.pdf", i), mediaType: "application/pdf", fallback: next}
	}
	root, err := parseXML(t.Context(), []byte(opf("", "", `<spine><itemref idref="loop"/><itemref idref="5"/><itemref idref="0"/></spine>`)), false)
	if err != nil {
		t.Fatal(err)
	}
	b := &book{pkg: &bookPackage{}}
	if err := b.readSpine(rootOf(root), items, false); err != nil {
		t.Fatal(err)
	}
	// Items that fall back to each other end the search; a long chain is
	// followed to its end.
	if len(b.spine) != 2 || b.spine[1].path != "last.xhtml" {
		t.Errorf("spine %+v, want the end of the chain once", b.spine)
	}
}

func TestTableOfContents_Deep(t *testing.T) {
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
}

// TestConvert_ChargesItsLists checks that the items of a book's manifest and
// the entries of its table of contents are charged, those that print nothing
// too.
func TestConvert_ChargesItsLists(t *testing.T) {
	const n = 3000
	held := func(items, entries int) int64 {
		var manifest strings.Builder
		for i := range items {
			manifest.WriteString(item(fmt.Sprintf("x%d.css", i)))
		}
		nav := xhtml("", `<nav epub:type="toc"><ol>`+strings.Repeat(`<li><a href="c0.xhtml">x</a></li>`, entries)+`</ol></nav>`)
		files := chapters("", manifest.String()+item("nav.xhtml", `properties="nav"`), []string{xhtml("", "one")}, file{"OPS/nav.xhtml", nav})
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
		defer done()
		if _, err := Convert(ctx, bytes.NewReader(zipped(t, files)), testFonts(t), Options{}); err != nil {
			t.Fatal(err)
		}
		return mem.Held()
	}
	base := held(0, 1)
	for name, got := range map[string]int64{"manifest": held(n, 1), "table of contents": held(0, n)} {
		if got -= base; got < n*itemCost {
			t.Errorf("%s: %d bytes for %d items, want %d each or more", name, got, n, itemCost)
		}
	}
}

func TestWarnings_Caps(t *testing.T) {
	var l warnings
	for i := range maxWarnings + 10 {
		l.note(warn.CSSInvalid, warn.Omitted, "%d", i)
		l.note(warn.CSSInvalid, warn.Omitted, "%d", i)
	}
	if len(l.list) != maxWarnings+1 || l.list[maxWarnings].Code != warn.ContentUnsupported {
		t.Errorf("%d warnings, the last %v", len(l.list), l.list[len(l.list)-1])
	}
}

func TestOpen_ObfuscatedFontIsBounded(t *testing.T) {
	data := zipBomb(t, nil, "b.ttf", 32<<20, 1<<14)
	src, err := office.ReadSource(t.Context(), bytes.NewReader(data), office.SourceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 8 << 20})
	defer done()
	p, err := openPackage(ctx, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.keys["b.ttf"] = obfuscation{key: []byte{1}, n: 10}
	if _, err := p.Open("b.ttf"); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("err = %v, want limits.ErrMemoryBudget", err)
	}
}

func TestParseXML_Caps(t *testing.T) {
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

// TestConvert_ChargesTheBytesOfAChapter checks that a chapter counts for the
// bytes it inflates to while it is read and parsed, its comments included.
func TestConvert_ChargesTheBytesOfAChapter(t *testing.T) {
	const size = 8 << 20
	data := zipped(t, chapters("", "", []string{strings.Replace(xhtml("", "<p>one</p>"), "<body", "<!--"+strings.Repeat(" ", size)+"--><body", 1)}))
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 128 << 20})
	defer done()
	if _, err := Convert(ctx, bytes.NewReader(data), testFonts(t), Options{}); err != nil {
		t.Fatal(err)
	}
	// The chapter, and the comment the decoder gathers.
	if peak := mem.Peak(); peak < 4*size {
		t.Errorf("a chapter of %d bytes takes %d of the budget", size, peak)
	}
}
