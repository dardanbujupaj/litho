package jpx

import (
	"encoding/binary"
	"errors"
	"math"
	"runtime"
	"slices"
	"testing"
)

// sizCodestream returns a main header of the given image area and tile width,
// with one line of tiles and components of 8 bits, subsampled as far as SIZ
// allows, followed by an empty tile-part per tile.
func sizCodestream(x, y, tileW uint32, components, tiles int) []byte {
	b := []byte{0xFF, 0x4F, 0xFF, 0x51}
	b = binary.BigEndian.AppendUint16(b, uint16(38+3*components))
	b = append(b, 0, 0)
	for _, v := range []uint32{x, y, 0, 0, tileW, y, 0, 0} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = binary.BigEndian.AppendUint16(b, uint16(components))
	separation := byte(255)
	if components == 1 {
		separation = 1
	}
	for range components {
		b = append(b, 7, separation, separation)
	}
	// COD: LRCP, one layer, no level, 64 x 64 code-blocks, the 5-3 filter.
	b = append(b, 0xFF, 0x52, 0, 12, 0, 0, 0, 1, 0, 0, 4, 4, 0, 1)
	// QCD: no quantization, two guard bits, exponent 9.
	b = append(b, 0xFF, 0x5C, 0, 4, 0x40, 0x48)
	for i := range tiles {
		b = append(b, 0xFF, 0x90, 0, 10)
		b = binary.BigEndian.AppendUint16(b, uint16(i))
		b = append(b, 0, 0, 0, 14, 0, 1, 0xFF, 0x93)
	}
	return append(b, 0xFF, 0xD9)
}

// TestDescribe_TileHeadersCostWhatTheyHold reads a codestream of 77 KB that
// states 2 000 tiles of 16 384 components: a slot per component in each tile's
// header would take 750 MiB. It does not run in parallel, since it reads the
// allocations of the process.
func TestDescribe_TileHeadersCostWhatTheyHold(t *testing.T) {
	data := sizCodestream(2000, 1, 1, maxComponents, 2000)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Describe(data, DefaultMaxSamples); err != nil {
		t.Fatalf("Describe: %v", err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 64<<20 {
		t.Errorf("Describe allocated %d MiB for %d bytes of headers", got>>20, len(data))
	}
}

// TestDescribe_RefusesSamplesPastInt64 reads an image whose width times height
// wraps an int64, under a cap neither side passes.
func TestDescribe_RefusesSamplesPastInt64(t *testing.T) {
	t.Parallel()

	data := sizCodestream(math.MaxUint32, math.MaxUint32, math.MaxUint32, 1, 1)
	_, err := Describe(data, 1<<40)
	// A 32-bit platform refuses the grid itself.
	if !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrUnsupported) {
		t.Errorf("Describe = %v, want ErrTooLarge", err)
	}
}

// TestReadPacketHeader_LengthOf32Bits reads a segment length that fills
// maxLengthBits: it is a length past any data, never a negative one.
func TestReadPacketHeader_LengthOf32Bits(t *testing.T) {
	t.Parallel()

	r := &headerReader{data: slices.Repeat([]byte{0xFF, 0x7F}, 3)}
	n, err := r.bits(maxLengthBits)
	if err != nil {
		t.Fatalf("bits: %v", err)
	}
	if uint64(n) != min(math.MaxUint32, math.MaxInt) {
		t.Errorf("bits = %d, want 2^32 - 1 or the largest int", n)
	}
}

// TestHeader_ROIPerTile checks that a tile's RGN overrides the main one for
// the component it names alone, and that a second one is refused.
func TestHeader_ROIPerTile(t *testing.T) {
	t.Parallel()

	tl := &tile{}
	if err := tl.applyRGN([]byte{1, 0, 5}, 3); err != nil {
		t.Fatalf("applyRGN: %v", err)
	}
	if shift, ok := tl.roi[1]; !ok || shift != 5 || len(tl.roi) != 1 {
		t.Errorf("roi = %v, want 5 for component 1", tl.roi)
	}
	if err := tl.applyRGN([]byte{1, 0, 5}, 3); !errors.Is(err, ErrMalformed) {
		t.Errorf("second RGN = %v, want ErrMalformed", err)
	}
}
