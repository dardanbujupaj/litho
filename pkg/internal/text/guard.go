package text

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"unicode"

	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/shaping"
)

// errGoTextUnsafe reports a font program that would make go-text's parser
// panic. Litho never recovers from a panic, so it refuses such a program
// before go-text reads it.
var errGoTextUnsafe = errors.New("font program go-text cannot parse safely")

// goTextTables are the tables of a face [checkGoTextSafe] reads, each nil
// when the face has none or, for gdef, when the caller only indexes the face,
// and the length of its glyf table, 0 without one.
type goTextTables struct {
	cmap, head, maxp, loca, hhea, vhea, gdef []byte
	glyfLen                                  int64
}

// checkGoTextSafe refuses a face whose tables hold a construct go-text
// v0.3.5 panics on instead of returning an error:
//
//   - a cmap format 4 segment whose idRangeOffset points before the
//     glyphIdArray (ISO/IEC 14496-22, cmap format 4): go-text indexes the
//     array with a negative offset;
//   - a loca entry that decreases or points past the glyf table (ISO/IEC
//     14496-22, loca table): go-text slices glyf with it unchecked;
//   - an hhea numberOfHMetrics or a vhea numOfLongVerMetrics above maxp's
//     numGlyphs (ISO/IEC 14496-22, hhea and vhea tables): go-text sizes the
//     side bearing array with the negative difference; or of 0 for a face
//     with glyphs, where the specification asks for at least one: go-text
//     reads the advance of the last long metric, which does not exist;
//   - a GDEF markGlyphSetsDefOffset or itemVarStoreOffset past the table
//     (ISO/IEC 14496-22, GDEF header): go-text slices the table with it
//     unchecked.
//
// It also refuses a cmap subtable of more than [maxCmapCodes] characters.
//
// A table litho cannot read here is left to go-text, which reports its own
// error.
func checkGoTextSafe(t goTextTables) error {
	cmap := t.cmap
	if err := checkLoca(t.head, t.maxp, t.loca, t.glyfLen); err != nil {
		return fmt.Errorf("%w: %w", errGoTextUnsafe, err)
	}
	if err := checkLongMetrics(t.maxp, t.hhea, "hhea"); err != nil {
		return fmt.Errorf("%w: %w", errGoTextUnsafe, err)
	}
	if err := checkLongMetrics(t.maxp, t.vhea, "vhea"); err != nil {
		return fmt.Errorf("%w: %w", errGoTextUnsafe, err)
	}
	if err := checkGDEF(t.gdef); err != nil {
		return fmt.Errorf("%w: %w", errGoTextUnsafe, err)
	}
	if len(cmap) < 4 {
		return nil
	}
	numTables := int(binary.BigEndian.Uint16(cmap[2:]))
	for i := range numTables {
		rec := 4 + 8*i
		if rec+8 > len(cmap) {
			return nil
		}
		off := binary.BigEndian.Uint32(cmap[rec+4:])
		if uint64(off)+2 > uint64(len(cmap)) {
			continue
		}
		sub := cmap[off:]
		if err := checkCmapCodes(sub); err != nil {
			return fmt.Errorf("cmap subtable %d: %w", i, err)
		}
		if binary.BigEndian.Uint16(sub) != 4 {
			continue
		}
		if err := checkCmap4(sub); err != nil {
			return fmt.Errorf("%w: cmap subtable %d: %w", errGoTextUnsafe, i, err)
		}
	}
	return nil
}

// checkLongMetrics checks that the long metrics count of header, an hhea or
// vhea table, lies between 1 and maxp's numGlyphs. Both tables share the
// layout: the count is the last uint16 of their 36 bytes.
func checkLongMetrics(maxp, header []byte, tag string) error {
	if len(maxp) < 6 || len(header) < 36 {
		return nil
	}
	numGlyphs := binary.BigEndian.Uint16(maxp[4:])
	if long := binary.BigEndian.Uint16(header[34:]); long > numGlyphs || (long == 0 && numGlyphs > 0) {
		return fmt.Errorf("%s counts %d long metrics for %d glyphs", tag, long, numGlyphs)
	}
	return nil
}

// checkGDEF checks the offsets that versions 1.2 and 1.3 of the header of
// gdef, a GDEF table, add to it.
func checkGDEF(gdef []byte) error {
	if len(gdef) < 4 {
		return nil
	}
	minor := binary.BigEndian.Uint16(gdef[2:])
	if minor >= 2 && len(gdef) >= 14 {
		if off := binary.BigEndian.Uint16(gdef[12:]); int(off) > len(gdef) {
			return fmt.Errorf("GDEF markGlyphSetsDefOffset %d past a table of %d bytes", off, len(gdef))
		}
	}
	if minor >= 3 && len(gdef) >= 18 {
		if off := binary.BigEndian.Uint32(gdef[14:]); uint64(off) > uint64(len(gdef)) {
			return fmt.Errorf("GDEF itemVarStoreOffset %d past a table of %d bytes", off, len(gdef))
		}
	}
	return nil
}

// boundedCmap is the character map of a font less the characters it maps
// past the font's last glyph, which the font holds no advance or outline
// for: another face draws them.
type boundedCmap struct {
	font.Cmap
	// glyphs is the number of glyphs of the font.
	glyphs font.GID
}

// Lookup returns the glyph of r, false when the font has none.
func (c boundedCmap) Lookup(r rune) (font.GID, bool) {
	gid, ok := c.Cmap.Lookup(r)
	if !ok || gid >= c.glyphs {
		return 0, false
	}
	return gid, true
}

// boundGlyphs makes each glyph of out a layout table substituted past the
// last glyph of the font of face the missing glyph.
func boundGlyphs(face *font.Face, out *shaping.Output) {
	c, ok := face.Cmap.(boundedCmap)
	if !ok {
		return
	}
	for i := range out.Glyphs {
		if g := &out.Glyphs[i]; g.GlyphID >= c.glyphs {
			g.GlyphID = 0
		}
	}
}

// dropUnknownIndices removes from l, the scripts and features of a GSUB or
// GPOS table, the features and the lookups its lists do not hold, lookups
// being the length of the lookup list. go-text indexes the lists unchecked
// when it shapes, and HarfBuzz ignores such an entry.
func dropUnknownIndices(l *font.Layout, lookups int) {
	drop := func(indices []uint16, n int) []uint16 {
		return slices.DeleteFunc(indices, func(i uint16) bool { return int(i) >= n })
	}
	for i := range l.Scripts {
		s := &l.Scripts[i]
		if d := s.DefaultLangSys; d != nil {
			d.FeatureIndices = drop(d.FeatureIndices, len(l.Features))
		}
		for j := range s.LangSys {
			s.LangSys[j].FeatureIndices = drop(s.LangSys[j].FeatureIndices, len(l.Features))
		}
	}
	for i := range l.Features {
		l.Features[i].LookupListIndices = drop(l.Features[i].LookupListIndices, lookups)
	}
	for i := range l.FeatureVariations {
		subs := l.FeatureVariations[i].Substitutions.Substitutions
		for j := range subs {
			subs[j].AlternateFeature.LookupListIndices = drop(subs[j].AlternateFeature.LookupListIndices, lookups)
		}
	}
}

// maxCmapCodes bounds the characters the ranges of a cmap subtable add up
// to. Embedding a font reads them one by one, and ranges that overlap, 12
// bytes each, could ask for a million characters apiece. Anti-DoS guard,
// not spec-mandated: Unicode has 1 114 112 code points, and the ranges of a
// subtable are in order and apart (ISO/IEC 14496-22, cmap).
const maxCmapCodes = 1 << 21

// checkCmapCodes checks sub, a cmap subtable, against [maxCmapCodes] when
// it is of format 4 or 12, whose ranges can overlap.
func checkCmapCodes(sub []byte) error {
	be := binary.BigEndian
	var codes uint64
	add := func(first, last uint32) bool {
		if first <= last {
			codes += uint64(last-first) + 1
		}
		return codes <= maxCmapCodes
	}
	switch be.Uint16(sub) {
	case 4:
		if len(sub) < 14 {
			return nil
		}
		n := int(be.Uint16(sub[6:]) / 2)
		if len(sub) < 16+4*n {
			return nil
		}
		for i := range n {
			if !add(uint32(be.Uint16(sub[16+2*n+2*i:])), uint32(be.Uint16(sub[14+2*i:]))) {
				return errCmapCodes
			}
		}
	case 12:
		if len(sub) < 16 {
			return nil
		}
		n := min(int64(be.Uint32(sub[12:])), int64(len(sub)-16)/12)
		for i := range n {
			g := sub[16+12*i:]
			if !add(be.Uint32(g), min(be.Uint32(g[4:]), unicode.MaxRune)) {
				return errCmapCodes
			}
		}
	}
	return nil
}

// errCmapCodes reports a cmap subtable past [maxCmapCodes].
var errCmapCodes = fmt.Errorf("ranges of more than %d characters", maxCmapCodes)

// checkCmap4 checks the idRangeOffset of every segment of the cmap format 4
// subtable sub against the segment's position.
func checkCmap4(sub []byte) error {
	if len(sub) < 14 {
		return nil
	}
	segCount := int(binary.BigEndian.Uint16(sub[6:]) / 2)
	start := 16 + 2*segCount
	ranges := 16 + 6*segCount
	if len(sub) < ranges+2*segCount {
		return nil
	}
	for i := range segCount {
		startCode := binary.BigEndian.Uint16(sub[start+2*i:])
		rangeOffset := int(binary.BigEndian.Uint16(sub[ranges+2*i:]))
		if startCode != 0xFFFF && rangeOffset != 0 && rangeOffset/2+i < segCount {
			return fmt.Errorf("segment %d: idRangeOffset %d points before the glyph array", i, rangeOffset)
		}
	}
	return nil
}

// checkLoca checks that every glyph's loca range lies within a glyf table
// of glyfLen bytes and does not run backwards. A table litho cannot read is
// left to go-text.
func checkLoca(head, maxp, loca []byte, glyfLen int64) error {
	if len(head) < 54 || len(maxp) < 6 || loca == nil {
		return nil
	}
	numGlyphs := int(binary.BigEndian.Uint16(maxp[4:]))
	long := int16(binary.BigEndian.Uint16(head[50:])) == 1 //nolint:gosec // reinterprets the indexToLocFormat bits as the int16 the table stores
	entry := func(i int) uint64 {
		if long {
			return uint64(binary.BigEndian.Uint32(loca[4*i:]))
		}
		return 2 * uint64(binary.BigEndian.Uint16(loca[2*i:]))
	}
	size := 2
	if long {
		size = 4
	}
	if len(loca) < size*(numGlyphs+1) { // fits int: numGlyphs is a uint16 count
		return nil
	}
	glyf := uint64(max(glyfLen, 0))
	for i := range numGlyphs {
		start, end := entry(i), entry(i+1)
		if start != end && (start > end || end > glyf) {
			return fmt.Errorf("glyph %d: loca range [%d, %d) outside a glyf table of %d bytes", i, start, end, glyf)
		}
	}
	return nil
}
