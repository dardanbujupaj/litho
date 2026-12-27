package fontbuild

import (
	"bytes"
	"encoding/binary"
)

// WithTable returns program, a single sfnt program, with data as its table
// tag, in place of the one it holds if any, or without that table when data
// is nil.
func WithTable(program []byte, tag string, data []byte) []byte {
	tables := make(map[string][]byte)
	for i := range int(binary.BigEndian.Uint16(program[4:])) {
		rec := program[12+16*i:]
		off, n := binary.BigEndian.Uint32(rec[8:]), binary.BigEndian.Uint32(rec[12:])
		tables[string(rec[:4])] = program[off : off+n]
	}
	if data == nil {
		delete(tables, tag)
	} else {
		tables[tag] = data
	}
	return sfnt(binary.BigEndian.Uint32(program), tables)
}

// ManyToOneCmap returns a cmap table whose one subtable, of format 13
// (OpenType 1.9.1, cmap, "Format 13: Many-to-one range mappings"), maps
// every character from first to last to glyph gid, as fonts that draw one
// placeholder for a whole block do.
func ManyToOneCmap(first, last rune, gid uint16) []byte {
	var b bytes.Buffer
	be16(&b, 0)             // version
	be16(&b, 1)             // numTables
	be16(&b, 0)             // platformID, Unicode
	be16(&b, 4)             // encodingID, full repertoire
	be32(&b, 12)            // offset
	be16(&b, 13)            // format
	be16(&b, 0)             // reserved
	be32(&b, 28)            // length
	be32(&b, 0)             // language
	be32(&b, 1)             // numGroups
	be32(&b, uint32(first)) //nolint:gosec // a character of a test font
	be32(&b, uint32(last))  //nolint:gosec // likewise
	be32(&b, uint32(gid))
	return b.Bytes()
}
