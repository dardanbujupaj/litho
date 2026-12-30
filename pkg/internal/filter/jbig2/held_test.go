package jbig2

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// exportsAgain returns a symbol dictionary segment that defines no symbol and
// exports the n symbols of dictionary 0. With retain it keeps its contexts,
// those of template.
func exportsAgain(number uint32, n, template int, retain bool) []byte {
	e := newMQEncoder()
	var iaex encInt
	iaex.encode(e, 0, false)
	iaex.encode(e, int64(n), false)
	flags := uint16(template << 10)
	if retain {
		flags |= 0x200
	}
	data := binary.BigEndian.AppendUint16(nil, flags)
	for _, a := range encNominalAT[template] {
		data = append(data, byte(int8(a[0])), byte(int8(a[1])))
	}
	data = binary.BigEndian.AppendUint32(data, uint32(n))
	data = binary.BigEndian.AppendUint32(data, 0)
	data = append(data, e.flush()...)

	h := binary.BigEndian.AppendUint32(nil, number)
	h = append(h, typeSymbolDictionary, 1<<5, 0, 1)
	h = binary.BigEndian.AppendUint32(h, uint32(len(data)))
	return concat(h, data)
}

// noWidth returns n symbols that hold no pixel.
func noWidth(n int) []*Bitmap {
	syms := make([]*Bitmap, n)
	for i := range syms {
		syms[i] = &Bitmap{Height: 1}
	}
	return syms
}

// TestDecode_ChargesWhatDictionariesHold pins that the budget counts what a
// dictionary leaves in memory, not the pixels it codes alone: symbols of no
// width, the symbols of another dictionary exported again, retained contexts
// and one-pixel patterns each take a few bits of data at most.
func TestDecode_ChargesWhatDictionariesHold(t *testing.T) {
	t.Parallel()

	const symbols = 4096
	gb := func() []encContext { return make([]encContext, genericContexts(2)) }
	base := symbolDictSegment(0, nil, noWidth(symbols), 0, false, false, gb())
	few := symbolDictSegment(0, nil, noWidth(1), 0, false, false, gb())
	patterns := make([]*Bitmap, symbols)
	for i := range patterns {
		patterns[i] = &Bitmap{Width: 1, Height: 1, Stride: 1, Data: []byte{0}}
	}
	page := segmentBytes(0, typePageInformation, 1, concat([]byte{0, 0, 0, 8, 0, 0, 0, 8}, make([]byte, 11)))

	for _, tc := range []struct {
		name    string
		base    []byte
		segment func(number uint32) []byte
		// held is what one segment keeps, at least.
		held int
	}{
		{"symbols of no width", nil, func(n uint32) []byte {
			return symbolDictSegment(n, nil, noWidth(symbols), 0, false, false, gb())
		}, symbols * 48},
		{"symbols exported again", base, func(n uint32) []byte { return exportsAgain(n, symbols, 2, false) }, symbols * 8},
		{"retained contexts", few, func(n uint32) []byte { return exportsAgain(n, 1, 0, true) }, 2 * genericContexts(0)},
		{"patterns of one pixel", nil, func(n uint32) []byte { return patternDictSegment(n, patterns, 0) }, symbols * 48},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			const limit = 1 << 20
			one := tc.segment(1)
			if _, err := Decode(context.Background(), concat(page, tc.base, one), nil, limit); err != nil {
				t.Fatalf("Decode with one dictionary: %v", err)
			}
			data := concat(page, tc.base)
			for n := range maxDecodedAreas*limit/tc.held + 1 {
				data = append(data, tc.segment(uint32(n+1))...)
			}
			if _, err := Decode(context.Background(), data, nil, limit); !errors.Is(err, ErrTooLarge) {
				t.Errorf("dictionaries of %d bytes of data that hold more than %d: err = %v, want ErrTooLarge", len(data), maxDecodedAreas*limit, err)
			}
		})
	}
}

// TestDecodeHalftone_ChargesTheGrid pins that the values of a grid are counted
// where its one pattern has no width and so costs nothing to draw.
func TestDecodeHalftone_ChargesTheGrid(t *testing.T) {
	t.Parallel()

	h := encHalftone{width: 8, height: 8, gridW: 1000, gridH: 1000}
	raw := halftoneSegment(2, 1, h, make([]int, h.gridW*h.gridH), 1, 0, 1)
	seg, _, err := parseSegment(raw)
	if err != nil {
		t.Fatalf("parseSegment: %v", err)
	}
	b := &budget{}
	if _, _, err := decodeHalftone(context.Background(), seg, &patternDict{patterns: []*Bitmap{{Height: 1}}}, b); err != nil {
		t.Fatalf("decodeHalftone: %v", err)
	}
	if want := int64(2 * h.gridW * h.gridH); b.used < want {
		t.Errorf("a grid of %d cells is charged %d units, want at least %d", h.gridW*h.gridH, b.used, want)
	}
}

// TestDecode_SymbolPastTheCapIsALimit pins that a symbol larger than the cap
// is reported as one that a larger budget admits.
func TestDecode_SymbolPastTheCapIsALimit(t *testing.T) {
	t.Parallel()

	page := segmentBytes(0, typePageInformation, 1, concat([]byte{0, 0, 0, 8, 0, 0, 0, 8}, make([]byte, 11)))
	dict := symbolDictSegment(1, nil, []*Bitmap{testImage(64, 64, 1)}, 0, false, false, make([]encContext, genericContexts(2)))
	if _, err := Decode(context.Background(), concat(page, dict), nil, 100); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a 512-byte symbol under a 100-byte cap: err = %v, want ErrTooLarge", err)
	}
	if _, err := Decode(context.Background(), concat(page, dict), nil, 2048); err != nil {
		t.Errorf("a 512-byte symbol under a 2048-byte cap: %v", err)
	}
}
