package truetype

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// segments12 returns a format 12 subtable of groups, a first code, a last one
// and the glyph of the first.
func segments12(groups [][3]uint32) []byte {
	b := binary.BigEndian
	out := []byte{0, 12, 0, 0}
	for _, v := range []int{16 + 12*len(groups), 0, len(groups)} {
		out = b.AppendUint32(out, uint32(v)) //nolint:gosec // a test table is small.
	}
	for _, g := range groups {
		for _, v := range g {
			out = b.AppendUint32(out, v)
		}
	}
	return out
}

// segments4 returns a format 4 subtable of the same groups.
func segments4(groups [][3]uint32) []byte {
	b := binary.BigEndian
	out := []byte{0, 4, 0, 0, 0, 0}
	out = b.AppendUint16(out, uint16(2*len(groups))) //nolint:gosec // a test table is small.
	out = append(out, 0, 0, 0, 0, 0, 0)
	columns := [4]func(g [3]uint32) uint32{
		func(g [3]uint32) uint32 { return g[1] },
		func(g [3]uint32) uint32 { return g[0] },
		func(g [3]uint32) uint32 { return g[2] - g[0] },
		func([3]uint32) uint32 { return 0 },
	}
	for i, column := range columns {
		if i == 1 {
			out = append(out, 0, 0) // reservedPad
		}
		for _, g := range groups {
			out = b.AppendUint16(out, uint16(column(g))) //nolint:gosec // the delta is modulo 65536.
		}
	}
	return out
}

// TestOverlappingCmapSegmentsFail reads subtables whose segments all cover the
// same codes. Each took its own walk over them, so a few kilobytes cost
// seconds.
func TestOverlappingCmapSegmentsFail(t *testing.T) {
	t.Parallel()
	groups := make([][3]uint32, 40)
	for i := range groups {
		groups[i] = [3]uint32{0, 0xFFF0, 1}
	}
	ctx := context.Background()
	for name, sub := range map[string][]byte{"format 4": segments4(groups), "format 12": segments12(groups)} {
		visited := 0
		if err := visitCmapSubtable(ctx, sub, func(uint32, uint16) { visited++ }); !errors.Is(err, ErrInvalidFont) {
			t.Errorf("%s: visiting gave %v, want ErrInvalidFont", name, err)
		}
		if visited > maxUnicodeCodePoint+1 {
			t.Errorf("%s: visited %d codes, more than Unicode has", name, visited)
		}
		cmap := append([]byte{0, 0, 0, 1, 0, 3, 0, 10, 0, 0, 0, 12}, sub...)
		if _, err := parseCmap(ctx, cmap); !errors.Is(err, ErrInvalidFont) {
			t.Errorf("%s: the glyph to character map gave %v, want ErrInvalidFont", name, err)
		}
	}
}

// TestUnsortedCmapSegmentsRead holds the readers to what they give a font whose
// segments are out of order and overlap: the later glyph of a code, and the
// first code of a glyph.
func TestUnsortedCmapSegmentsRead(t *testing.T) {
	t.Parallel()
	groups := [][3]uint32{{'C', 'E', 3}, {'A', 'C', 7}}
	ctx := context.Background()
	for name, sub := range map[string][]byte{"format 4": segments4(groups), "format 12": segments12(groups)} {
		codes, _, err := decodeCmapSubtable(ctx, sub)
		if err != nil || len(codes) != 5 || codes['A'] != 7 || codes['C'] != 9 || codes['E'] != 5 {
			t.Errorf("%s: codes = %v, %v", name, codes, err)
		}
		runes, err := parseCmap(ctx, append([]byte{0, 0, 0, 1, 0, 3, 0, 10, 0, 0, 0, 12}, sub...))
		if err != nil || len(runes) != 6 || runes[3] != 'C' || runes[9] != 'C' {
			t.Errorf("%s: runes = %v, %v", name, runes, err)
		}
	}
	// Every code point once is what the format allows at most.
	n := 0
	if err := visitCmapSubtable(ctx, segments12([][3]uint32{{0x8000, maxUnicodeCodePoint, 1}, {0, 0x7FFF, 1}}), func(uint32, uint16) { n++ }); err != nil || n == 0 {
		t.Errorf("a subtable of all of Unicode: %v after %d codes", err, n)
	}
}
