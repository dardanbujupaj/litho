package cfb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/gotenberg/litho/internal/cfbtest"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// testRand returns a deterministic byte source.
func testRand(seed byte) func(n int) []byte {
	r := rand.New(rand.NewChaCha8([32]byte{seed})) //nolint:gosec // deterministic test bytes, not keys
	return func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(r.Uint32())
		}
		return b
	}
}

func readBytes(doc []byte) (*File, error) {
	return Read(context.Background(), bytes.NewReader(doc), int64(len(doc)))
}

func TestRead_Streams(t *testing.T) {
	rnd := testRand(7)
	small, big, empty := rnd(100), rnd(9000), []byte{}
	for _, major := range []uint16{3, 4} {
		doc := cfbtest.Build(t, major, []cfbtest.Entry{{Name: "Small", Data: small}, {Name: "Big", Data: big}, {Name: "Empty", Data: empty}})
		f, err := readBytes(doc)
		if err != nil {
			t.Fatalf("version %d: %v", major, err)
		}
		for _, tc := range []struct {
			name string
			want []byte
		}{{"small", small}, {"BIG", big}, {"Empty", empty}} {
			got, ok, err := f.Stream(context.Background(), tc.name)
			if err != nil || !ok || !bytes.Equal(got, tc.want) {
				t.Errorf("version %d, stream %s: %d bytes, %v, %v", major, tc.name, len(got), ok, err)
			}
		}
		if _, ok, _ := f.Stream(context.Background(), "Missing"); ok {
			t.Errorf("version %d: a missing stream was found", major)
		}
	}
}

func TestRead_TruncatedLastSector(t *testing.T) {
	big := testRand(8)(5000)
	doc := cfbtest.Build(t, 3, []cfbtest.Entry{{Name: "Big", Data: big}})
	// Build puts the FAT last; move nothing, drop the zero tail of the
	// last FAT sector the way some writers end a file early.
	f, err := readBytes(doc[:len(doc)-100])
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := f.Stream(context.Background(), "Big"); err != nil || !bytes.Equal(got, big) {
		t.Fatalf("stream after a short last sector: %v", err)
	}
}

func TestRead_DIFAT(t *testing.T) {
	data := testRand(9)(5000)
	doc := cfbtest.Build(t, 3, []cfbtest.Entry{{Name: "Big", Data: data}})
	le := binary.LittleEndian
	// Point all 109 header DIFAT slots and one DIFAT sector at the single FAT
	// sector: 110 FAT sectors, read through the DIFAT chain (MS-CFB, 2.5).
	// Free sectors pad the file to more sectors than FAT sectors.
	doc = append(doc, make([]byte, 110*512)...)
	fatSector := le.Uint32(doc[0x4C:])
	difat := make([]byte, 512)
	for i := range 127 {
		le.PutUint32(difat[4*i:], freeSect)
	}
	le.PutUint32(difat[0:], fatSector)
	le.PutUint32(difat[4*127:], endOfChain)
	difatSector := uint32((len(doc) - 512) / 512)
	doc = append(doc, difat...)
	for i := range headerDIFAT {
		le.PutUint32(doc[0x4C+4*i:], fatSector)
	}
	le.PutUint32(doc[0x2C:], 110)
	le.PutUint32(doc[0x44:], difatSector)
	le.PutUint32(doc[0x48:], 1)
	f, err := readBytes(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.fat) != 128 || f.nSectors > 128 {
		t.Errorf("FAT of %d entries for %d sectors, want one sector of it", len(f.fat), f.nSectors)
	}
	if got, _, err := f.Stream(context.Background(), "Big"); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("stream through the DIFAT: %v", err)
	}
	le.PutUint32(doc[0x48:], 0)
	if _, err := readBytes(doc); !errors.Is(err, office.ErrMalformed) {
		t.Errorf("DIFAT count short of the FAT: %v, want ErrMalformed", err)
	}
}

func TestRead_Malformed(t *testing.T) {
	le := binary.LittleEndian
	base := cfbtest.Build(t, 3, []cfbtest.Entry{{Name: "Big", Data: testRand(10)(5000)}, {Name: "Small", Data: []byte("abc")}})
	f, err := readBytes(base)
	if err != nil {
		t.Fatal(err)
	}
	big, _ := f.rootChild("Big")
	fatOff := (int(le.Uint32(base[0x4C:])) + 1) * 512
	dirOff := (int(le.Uint32(base[0x30:])) + 1) * 512
	edit := func(fn func(b []byte)) []byte {
		b := bytes.Clone(base)
		fn(b)
		return b
	}
	for _, tc := range []struct {
		name   string
		doc    []byte
		stream string
	}{
		{"short", base[:100], ""},
		{"byte order", edit(func(b []byte) { le.PutUint16(b[0x1C:], 0xFEFF) }), ""},
		{"sector shift", edit(func(b []byte) { le.PutUint16(b[0x1E:], 10) }), ""},
		{"mini shift", edit(func(b []byte) { le.PutUint16(b[0x20:], 7) }), ""},
		{"cutoff", edit(func(b []byte) { le.PutUint32(b[0x38:], 8192) }), ""},
		{"FAT count", edit(func(b []byte) { le.PutUint32(b[0x2C:], 1<<20) }), ""},
		{"FAT sector", edit(func(b []byte) { le.PutUint32(b[0x4C:], 1<<20) }), ""},
		{"header only", base[:512], ""},
		{"directory sector", edit(func(b []byte) { le.PutUint32(b[0x30:], 1<<20) }), ""},
		{"root type", edit(func(b []byte) { b[dirOff+0x42] = typeStream }), ""},
		{"FAT cycle", edit(func(b []byte) { le.PutUint32(b[fatOff+4*int(big.start):], big.start) }), "Big"},
		{"FAT out of range", edit(func(b []byte) { le.PutUint32(b[fatOff+4*int(big.start):], 0xFFFFFF00) }), "Big"},
		{"short chain", edit(func(b []byte) { le.PutUint32(b[fatOff+4*int(big.start):], endOfChain) }), "Big"},
		{"stream size", edit(func(b []byte) { le.PutUint32(b[dirOff+dirEntryBytes+0x78:], 1<<30) }), "Big"},
		{"mini sector", edit(func(b []byte) { le.PutUint32(b[dirOff+2*dirEntryBytes+0x74:], 1000) }), "Small"},
		{"mini stream size", edit(func(b []byte) { le.PutUint64(b[dirOff+0x78:], 1<<20) }), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := readBytes(tc.doc)
			if err == nil && tc.stream != "" {
				_, _, err = f.Stream(context.Background(), tc.stream)
			}
			if !errors.Is(err, office.ErrMalformed) {
				t.Fatalf("got %v, want ErrMalformed", err)
			}
		})
	}
}

func TestRead_DirectoryCycle(t *testing.T) {
	le := binary.LittleEndian
	doc := cfbtest.Build(t, 3, []cfbtest.Entry{{Name: "A", Data: []byte("a")}, {Name: "B", Data: []byte("b")}})
	dirOff := (int(le.Uint32(doc[0x30:])) + 1) * 512
	// B's right sibling points back at A: the walk visits each entry once.
	le.PutUint32(doc[dirOff+2*dirEntryBytes+0x48:], 1)
	f, err := readBytes(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := f.Stream(context.Background(), "Missing"); ok {
		t.Fatal("found a missing stream")
	}
	if got, ok, err := f.Stream(context.Background(), "B"); !ok || err != nil || string(got) != "b" {
		t.Fatalf("stream B in a looping tree: %q %v %v", got, ok, err)
	}
}

func TestRead_Version3IgnoresHighSize(t *testing.T) {
	le := binary.LittleEndian
	doc := cfbtest.Build(t, 3, []cfbtest.Entry{{Name: "A", Data: []byte("abc")}})
	dirOff := (int(le.Uint32(doc[0x30:])) + 1) * 512
	le.PutUint32(doc[dirOff+dirEntryBytes+0x7C:], 0xDEADBEEF)
	f, err := readBytes(doc)
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := f.Stream(context.Background(), "A"); err != nil || string(got) != "abc" {
		t.Fatalf("got %q, %v", got, err)
	}
}

// TestRead_KeepsEveryEntry checks that a directory of 70,000 entries is read
// to its last, and that the memory budget is charged for it before it is
// held.
func TestRead_KeepsEveryEntry(t *testing.T) {
	entries := make([]cfbtest.Entry, 70_000)
	for i := range entries {
		entries[i].Name = strconv.Itoa(i)
	}
	entries[len(entries)-1].Data = []byte("last")
	doc := cfbtest.Build(t, 4, entries)
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	f, err := Read(ctx, bytes.NewReader(doc), int64(len(doc)))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok, err := f.Stream(ctx, "69999"); !ok || err != nil || string(got) != "last" || mem.Held() < 70_000*dirEntryCost {
		t.Errorf("last stream %q, %t, %v; %d bytes held", got, ok, err, mem.Held())
	}
	ctx, _, done = limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	if _, err := Read(ctx, bytes.NewReader(doc), int64(len(doc))); limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("under 1 MiB: %v, want the budget's refusal", err)
	}
}
