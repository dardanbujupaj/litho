package glyph

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// TestCacheCountsTheGlyphMapsOfItsFonts loads fonts that embed no program and
// share one /CIDToGIDMap stream of 128 KB: each holds a table of its own, which
// the budget of the cache has to count.
func TestCacheCountsTheGlyphMapsOfItsFonts(t *testing.T) {
	t.Parallel()
	const fonts = 12
	objs := []string{fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", 2*maxCIDs, strings.Repeat("\x00", 2*maxCIDs))}
	for range fonts {
		objs = append(objs, "<< /Type /Font /Subtype /Type0 /BaseFont /T /Encoding /Identity-H /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /T /CIDToGIDMap 1 0 R >>] >>")
	}
	l := models.Limits{MaxStreamBytes: 2 << 20}
	cache := NewCache(fileOf(t, objs, document.WithLimits(l)), Options{})
	for num := 2; num <= fonts+1; num++ {
		if f := fixtureFont(t, cache, num); len(f.cidToGID) != maxCIDs {
			t.Fatalf("font %d maps %d CIDs, want %d", num, len(f.cidToGID), maxCIDs)
		}
		held := int64(0)
		for _, e := range cache.fonts {
			held += 2 * int64(len(e.font.cidToGID))
		}
		if limit := limits.MaxFontProgCacheBytes(l); held > limit || held > cache.bytes {
			t.Fatalf("after font %d the cache holds %d bytes of glyph maps and counts %d, over a budget of %d", num, held, cache.bytes, limit)
		}
	}
}

// TestCacheCountsThePostNamesOfItsFonts loads fonts over one program whose post
// table names tens of thousands of glyphs, in five bytes each. A font makes a
// map of those names when a glyph first needs one, long after the cache counted
// it.
func TestCacheCountsThePostNamesOfItsFonts(t *testing.T) {
	t.Parallel()
	const fonts, names = 4, 20000
	b := binary.BigEndian
	post := append([]byte{0, 2, 0, 0}, make([]byte, 28)...)
	post = b.AppendUint16(post, names)
	for i := range uint16(names) {
		post = b.AppendUint16(post, standardNames+i)
	}
	for i := range uint16(names) {
		post = b.AppendUint16(append(post, 2), i)
	}
	program := fontbuild.WithTable(fontbuild.TrueType{PostScriptName: "T", Family: "T", Subfamily: "Regular", Glyphs: glyphs}.Build(), "post", post)
	objs := []string{fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(program), program)}
	for range fonts {
		objs = append(objs, "<< /Type /Font /Subtype /TrueType /BaseFont /T /Encoding /WinAnsiEncoding /FirstChar 65 /LastChar 65 /Widths [600] /FontDescriptor << /Type /FontDescriptor /FontName /T /Flags 32 /FontFile2 1 0 R >> >>")
	}
	cache := NewCache(fileOf(t, objs), Options{})
	for num := 2; num <= fonts+1; num++ {
		if n := len(fixtureFont(t, cache, num).prog.sfnt().post()); n != names {
			t.Fatalf("font %d has %d names, want %d", num, n, names)
		}
	}
	// A slot of the map is a string header and a glyph ID.
	if least := int64(fonts * names * 24); cache.bytes < least {
		t.Errorf("the cache counts %d bytes for %d fonts of %d names, which hold %d at least", cache.bytes, fonts, names, least)
	}
}
