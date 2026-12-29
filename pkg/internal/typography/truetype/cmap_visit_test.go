package truetype

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// TestVisitSubtableGivesALaterGlyphLast holds [VisitSubtable] to its order: a
// code two groups map is given twice, and the glyph of the later group is the
// one [SubtableCodeToGID] keeps.
func TestVisitSubtableGivesALaterGlyphLast(t *testing.T) {
	t.Parallel()
	b := binary.BigEndian
	cmap := []byte{0, 0, 0, 1, 0, 3, 0, 10, 0, 0, 0, 12, 0, 12, 0, 0}
	for _, v := range []uint32{16 + 2*12, 0, 2, 'A', 'B', 5, 'B', 'B', 9} { // length, language, groups
		cmap = b.AppendUint32(cmap, v)
	}
	font := b.AppendUint32(nil, 0x00010000)
	font = append(font, 0, 1, 0, 0, 0, 0, 0, 0)
	font = append(font, "cmap"...)
	for _, v := range []uint32{0, 28, uint32(len(cmap))} { //nolint:gosec // a table of a few bytes.
		font = b.AppendUint32(font, v)
	}
	font = append(font, cmap...)

	full := CmapSubtable{PlatformID: 3, EncodingID: 10}
	type entry struct {
		code uint32
		gid  uint16
	}
	var got []entry
	if err := VisitSubtable(context.Background(), font, full, func(code uint32, gid uint16) { got = append(got, entry{code, gid}) }); err != nil {
		t.Fatalf("VisitSubtable: %v", err)
	}
	want := []entry{{'A', 5}, {'B', 6}, {'B', 9}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("visited %v, want %v", got, want)
	}
	m, err := SubtableCodeToGID(context.Background(), font, full)
	if err != nil || len(m) != 2 || m['A'] != 5 || m['B'] != 9 {
		t.Errorf("SubtableCodeToGID = %v, %v; want A to 5 and B to 9", m, err)
	}
	if err := VisitSubtable(context.Background(), font, CmapSubtable{PlatformID: 1}, func(uint32, uint16) {}); !errors.Is(err, ErrTableNotFound) {
		t.Errorf("an undeclared subtable gave %v, want ErrTableNotFound", err)
	}
}
