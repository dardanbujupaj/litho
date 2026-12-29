package glyph

import (
	"context"
	"math"
	"slices"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/typography/truetype"
)

// sfntTables are the cmap subtables and post table names of a TrueType or
// OpenType program that ISO 32000-1, 9.6.6.4 looks a simple font's codes up
// in. A subtable the program does not carry, or one litho cannot read, is
// nil.
//
// The cmap subtables stay nil until [sfntTables.readSimple] or
// [sfntTables.readSubstitute] reads them, before the font is shared. An
// embedded program of a Type 0 font never needs them: its codes select glyph
// IDs (9.7.4.2).
type sfntTables struct {
	// data is the program.
	data []byte
	// unicode is the (3,1) Microsoft Unicode BMP subtable, or failing it
	// the (3,10) full-repertoire or a (0,x) Unicode-platform one.
	unicode map[uint32]uint16
	// symbol is the (3,0) Microsoft Symbol subtable.
	symbol map[uint32]uint16
	// mac is the (1,0) Macintosh Roman subtable.
	mac map[uint32]uint16
	// post returns each post table glyph name with its glyph ID, the lowest
	// one when two glyphs share a name. It reads the table at the first call,
	// which a font whose shown codes all have a glyph in a cmap never makes,
	// and is safe for concurrent use.
	post func() map[string]uint16
}

// newSfntTables returns the tables of the program data, its cmap subtables
// not read yet.
func newSfntTables(data []byte) *sfntTables {
	return &sfntTables{data: data, post: sync.OnceValue(func() map[string]uint16 { return postNames(data) })}
}

// The cmap subtables ISO 32000-1, 9.6.6.4 names, and the full-repertoire one
// that stands in for the first (OpenType specification, cmap table).
var (
	windowsUnicode = truetype.CmapSubtable{PlatformID: 3, EncodingID: 1}
	windowsFull    = truetype.CmapSubtable{PlatformID: 3, EncodingID: 10}
	windowsSymbol  = truetype.CmapSubtable{PlatformID: 3, EncodingID: 0}
	macRoman       = truetype.CmapSubtable{PlatformID: 1, EncodingID: 0}
)

// symbolRanges are the ranges a (3,0) subtable holds a font's single-byte
// codes in, in the order they are tried (ISO 32000-1, 9.6.6.4).
var symbolRanges = [...]uint32{0x0000, 0xF000, 0xF100, 0xF200}

// maxUnicodeEncoding is the highest encoding ID the Unicode platform defines
// (OpenType specification, cmap table, platform 0). A bound of the format,
// doing anti-DoS duty: a cmap can declare 65535 records, and each one tried
// scans them all. Of the records past it, only the first is tried.
const maxUnicodeEncoding = 6

// readSimple reads the subtables an embedded program of a simple font has its
// codes looked up in. names is the glyph name of each code. It keeps the
// entries [Font.trueTypeGlyph] can ask for, a few hundred whatever the cmap
// maps: twelve bytes of a format 12 subtable map 65535 characters.
func (t *sfntTables) readSimple(ctx context.Context, names *nameTable) {
	subtables := t.subtables()
	if len(subtables) == 0 {
		return
	}
	// A code is looked up by the character of its name, and as a character.
	wanted := make(map[uint32]struct{}, 2*len(names))
	for code, name := range names {
		wanted[uint32(code)] = struct{}{} //nolint:gosec // code indexes a 256-entry table.
		if r, ok := glyphRune(name); ok {
			wanted[uint32(r)] = struct{}{} //nolint:gosec // a glyph name's rune is a Unicode scalar value.
		}
	}
	t.readUnicode(ctx, subtables, func(code uint32) bool { _, ok := wanted[code]; return ok })
	if slices.Contains(subtables, windowsSymbol) {
		t.symbol = t.read(ctx, windowsSymbol, func(code uint32) bool { return slices.Contains(symbolRanges[:], code&^0xFF) })
	}
	if slices.Contains(subtables, macRoman) {
		t.mac = t.read(ctx, macRoman, func(code uint32) bool { return code <= 0xFF })
	}
}

// readSubstitute reads the whole Unicode subtable, the one a substitute's
// glyphs are looked up in ([Font.selectSubstitute]).
func (t *sfntTables) readSubstitute(ctx context.Context) {
	t.readUnicode(ctx, t.subtables(), func(uint32) bool { return true })
}

// subtables lists the program's cmap subtables, none when the table does not
// read: a lookup that needs it then falls to the next route of 9.6.6.4,
// which is what a viewer does with a damaged table too.
func (t *sfntTables) subtables() []truetype.CmapSubtable {
	subtables, err := truetype.CmapSubtables(t.data)
	if err != nil {
		return nil
	}
	return subtables
}

// readUnicode reads the first of the Unicode subtables that maps a code,
// keeping the codes keep reports.
func (t *sfntTables) readUnicode(ctx context.Context, subtables []truetype.CmapSubtable, keep func(code uint32) bool) {
	for _, st := range [...]truetype.CmapSubtable{windowsUnicode, windowsFull} {
		if t.unicode == nil && slices.Contains(subtables, st) {
			t.unicode = t.read(ctx, st, keep)
		}
	}
	// The last slot is that of every encoding the format does not define.
	var tried [maxUnicodeEncoding + 2]bool
	for _, st := range subtables {
		if t.unicode != nil {
			return
		}
		// Two records of one encoding read as the first of them.
		if slot := min(st.EncodingID, maxUnicodeEncoding+1); st.PlatformID == 0 && !tried[slot] {
			tried[slot] = true
			t.unicode = t.read(ctx, st, keep)
		}
	}
}

// read returns the entries of the subtable st whose code keep reports, or nil
// when the subtable does not read or maps no code.
func (t *sfntTables) read(ctx context.Context, st truetype.CmapSubtable, keep func(code uint32) bool) map[uint32]uint16 {
	kept := make(map[uint32]uint16)
	mapped := false
	err := truetype.VisitSubtable(ctx, t.data, st, func(code uint32, gid uint16) {
		mapped = true
		if keep(code) {
			kept[code] = gid
		}
	})
	if err != nil || !mapped {
		return nil
	}
	return kept
}

const (
	// postNameBytes is one entry of the map of [postNames]: its share of the
	// map's slots, and a short name.
	postNameBytes = 60
	// standardNames is how many glyph names a post table can use without
	// holding them, those of the standard Macintosh order (OpenType
	// specification, post table).
	standardNames = 258
	// minPostName is what a post table spends on a name of its own: two bytes
	// of index, one of length, and two of text, since single bytes tell only
	// 256 names apart.
	minPostName = 5
)

// postSize estimates the bytes the map of [postNames] can take, from the
// length of the post table alone: the names are read when a glyph needs them,
// after the cache counted the font.
func (t *sfntTables) postSize() int64 {
	records, err := truetype.ParseTableDirectory(t.data)
	if err != nil {
		return 0
	}
	post, err := truetype.TableData(t.data, records, "post")
	if err != nil {
		return 0
	}
	return postNameBytes * int64(min(standardNames+len(post)/minPostName, math.MaxUint16))
}

// postNames reads the glyph names of data's post table, none when it does not
// read.
func postNames(data []byte) map[string]uint16 {
	// The read has no loop that checks a context.
	names, err := truetype.PostGlyphNames(context.Background(), data)
	if err != nil || len(names) == 0 {
		return nil
	}
	post := make(map[string]uint16, len(names))
	for gid, name := range names {
		if prev, ok := post[name]; !ok || gid < prev {
			post[name] = gid
		}
	}
	return post
}

// hasCmap reports whether the program carries any cmap subtable litho reads.
func (t *sfntTables) hasCmap() bool {
	return t.unicode != nil || t.symbol != nil || t.mac != nil
}
