package glyph

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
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
