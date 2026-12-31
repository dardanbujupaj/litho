package jbig2

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// textSegmentBytes codes a text region of 8 x 1 pixels over dictionary 0 whose
// header declares declared instances and whose data is coded.
func textSegmentBytes(number uint32, declared uint32, coded []byte) []byte {
	data := []byte{0, 0, 0, 8, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	data = append(data, 0, cornerTopLeft<<4) // arithmetic coding, strips of one
	data = binary.BigEndian.AppendUint32(data, declared)
	data = append(data, coded...)
	h := binary.BigEndian.AppendUint32(nil, number)
	h = append(h, typeImmediateText, 1<<5, 0, 1)
	h = binary.BigEndian.AppendUint32(h, uint32(len(data)))
	return concat(h, data)
}

// countedPage is a page of 8 x 1 pixels with a dictionary of n symbols of one
// black pixel.
func countedPage(n int) ([]byte, []*Bitmap) {
	syms := make([]*Bitmap, n)
	for i := range syms {
		syms[i] = &Bitmap{Width: 1, Height: 1, Stride: 1, Data: []byte{0x80}}
	}
	page := segmentBytes(1, typePageInformation, 1, concat([]byte{0, 0, 0, 8, 0, 0, 0, 1}, make([]byte, 11)))
	return concat(page, symbolDictSegment(0, nil, syms, 0, false, false, make([]encContext, genericContexts(2)))), syms
}

// TestDecode_CountsWithinTheBudget pins that a dictionary of more than a million
// symbols and a region of more than a million instances of them decode, and that
// a bitmap cap their memory or their time passes refuses them as one a larger
// cap admits.
func TestDecode_CountsWithinTheBudget(t *testing.T) {
	t.Parallel()
	const n = 1<<20 + 1
	data, syms := countedPage(n)
	instances := make([]encInstance, n)
	for i := range instances {
		instances[i] = encInstance{id: n - 1, s: int64(i % 2)}
	}
	coded := encodeText(textParams{strips: 1, syms: syms, refCorner: cornerTopLeft}, instances)
	data = concat(data, textSegmentBytes(2, n, coded))
	bm, err := Decode(context.Background(), data, nil, 0)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if bm.Data[0] != 0xC0 {
		t.Errorf("Decode draws %08b, want the first two pixels black", bm.Data[0])
	}
	if _, err := Decode(context.Background(), data, nil, 1<<20); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Decode under a cap of 1 MiB: %v, want %v", err, ErrTooLarge)
	}
}

// TestDecode_CountsPastTheData pins that a count the data does not hold is
// damage, which no larger cap decodes, and ends within the budget.
func TestDecode_CountsPastTheData(t *testing.T) {
	t.Parallel()
	page, syms := countedPage(2)
	coded := encodeText(textParams{strips: 1, syms: syms, refCorner: cornerTopLeft}, []encInstance{{}, {id: 1, s: 1}})
	dict := segmentBytes(3, typeSymbolDictionary, 1, concat([]byte{0x08, 0, 2, 0xFF}, []byte{0, 0, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF}, []byte{1, 2, 3}))
	for name, segment := range map[string][]byte{
		"instances": textSegmentBytes(2, 1<<31, coded),
		"symbols":   dict,
	} {
		if _, err := Decode(context.Background(), concat(page, segment), nil, 1<<20); !errors.Is(err, ErrMalformed) || errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v, want %v", name, err, ErrMalformed)
		}
	}
}

// TestParseCodeTable_OfManyLines pins that a code table holds as many lines as
// its data codes, each charged to the budget.
func TestParseCodeTable_OfManyLines(t *testing.T) {
	t.Parallel()
	const lines = 5000
	// Prefix lengths of four bits and range lengths of one: each line codes one
	// value, the first eight with a three-bit prefix and the rest with none.
	data := binary.BigEndian.AppendUint32([]byte{3 << 1, 0, 0, 0, 0}, lines)
	var bits, n int
	var acc byte
	put := func(v, width int) {
		for i := width - 1; i >= 0; i-- {
			acc = acc<<1 | byte(v>>i&1)
			if bits++; bits%8 == 0 {
				data = append(data, acc)
			}
		}
	}
	for n = range lines {
		prefix := 0
		if n >= lines-8 {
			prefix = 3
		}
		put(prefix, 4)
		put(0, 1)
	}
	put(0, 8)
	put(0, 8)
	b := &budget{}
	table, err := parseCodeTable(data, b)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := table.value(&bitReader{data: []byte{0xE0}}, "value"); err != nil || got != lines-1 {
		t.Errorf("the last line gives %d, %v; want %d", got, err, lines-1)
	}
	if b.used < lines*lineSize {
		t.Errorf("%d lines are charged %d bytes", lines, b.used)
	}
	if _, err := parseCodeTable(data, &budget{bytes: 1000}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("under a cap of 1000 bytes: %v, want %v", err, ErrTooLarge)
	}
}
