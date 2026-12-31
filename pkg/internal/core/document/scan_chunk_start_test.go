package document

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/xref"
)

// TestScansReadHeadersCutByAChunk puts the header of object 11047 at each
// place near the start of a later chunk of the two whole-file scans. A chunk
// that starts inside the number must not read it as that of object 1047, 47 or 7,
// which the file defines before.
func TestScansReadHeadersCutByAChunk(t *testing.T) {
	const header = "11047 0 obj"
	scans := []struct {
		name string
		scan func(t *testing.T, data []byte) map[int]xref.XRefEntry
	}{
		{"rebuild", func(t *testing.T, data []byte) map[int]xref.XRefEntry {
			doc := &Document{r: bytes.NewReader(data), size: int64(len(data))}
			if err := doc.rebuildXRef(t.Context()); err != nil {
				t.Fatal(err)
			}
			return doc.xrefEntries
		}},
		{"augment", func(t *testing.T, data []byte) map[int]xref.XRefEntry {
			entries, err := scanIndirectObjects(t.Context(), bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			return entries
		}},
	}
	for _, tt := range scans {
		t.Run(tt.name, func(t *testing.T) {
			var head strings.Builder
			first := map[int]int64{}
			for num, name := range map[int]string{1047: "1047", 47: "47", 7: "7"} {
				first[num] = int64(head.Len())
				head.WriteString(name + " 0 obj\nnull\nendobj\n")
			}
			// The bytes after the header outlast what two chunks share, or the
			// first chunk would take the whole file in.
			for at := scanChunkSize - len(header) - 1; at <= scanChunkSize+1; at++ {
				data := []byte(head.String() + strings.Repeat("%", at-head.Len()-1) + "\n" + header + "\nnull\nendobj\n" + strings.Repeat("%", 100))
				entries := tt.scan(t, data)
				if got := entries[11047].Offset; got != int64(at) {
					t.Errorf("header at %d: object 11047 is read at %d", at, got)
				}
				for num, want := range first {
					if got := entries[num].Offset; got != want {
						t.Errorf("header at %d: object %d is read at %d, want %d", at, num, got, want)
					}
				}
			}
		})
	}
}

// TestScansReadTheByteAfterACutHeader puts "7 0 object", which is no header, and
// a header with a long run of white space, where the first chunk of the two
// whole-file scans ends. Taken for a header, the first replaced object 7, which
// the file defines before.
func TestScansReadTheByteAfterACutHeader(t *testing.T) {
	t.Parallel()

	const defined = "7 0 obj\nnull\nendobj\n"
	for name, scan := range map[string]func([]byte) (map[int]xref.XRefEntry, error){
		"rebuild": func(data []byte) (map[int]xref.XRefEntry, error) {
			doc := &Document{r: bytes.NewReader(data), size: int64(len(data))}
			found, err := doc.scanForRebuild(t.Context())
			return found.entries, err
		},
		"augment": func(data []byte) (map[int]xref.XRefEntry, error) {
			return scanIndirectObjects(t.Context(), bytes.NewReader(data), int64(len(data)))
		},
	} {
		for before := range len("7 0 object") + 1 {
			at := scanChunkSize - before
			data := []byte(defined + strings.Repeat("%", at-len(defined)-1) + "\n7 0 object" + strings.Repeat("%", 100))
			entries, err := scan(data)
			if err != nil {
				t.Fatal(err)
			}
			if got := entries[7].Offset; got != 0 {
				t.Errorf("%s: \"7 0 object\" at %d of a chunk is read as object 7", name, at)
			}
		}
	}

	header := "12" + strings.Repeat(" ", 200) + "0" + strings.Repeat("\n", 200) + "obj"
	for _, before := range []int{1, 2, 100, 202, 203, 300, len(header) - 1, len(header)} {
		at := scanChunkSize - before
		data := []byte(strings.Repeat("%", at-1) + "\n" + header + "\nnull\nendobj")
		doc := &Document{r: bytes.NewReader(data), size: int64(len(data))}
		found, err := doc.scanForRebuild(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got := found.entries[12].Offset; got != int64(at) {
			t.Errorf("header of %d bytes at %d: object 12 is read at %d", len(header), at, got)
		}
	}
}

// TestAugmentScanSkipsANumberPastTheFormat asserts that an object number past 32
// bits names no object: wrapped, 2^64 + 7 replaced object 7. A generation past
// them reads as 0.
func TestAugmentScanSkipsANumberPastTheFormat(t *testing.T) {
	t.Parallel()

	const data = "7 0 obj\nnull\nendobj\n18446744073709551623 0 obj\nnull\nendobj\n8 18446744073709551617 obj\nnull\nendobj\n"
	entries, err := scanIndirectObjects(t.Context(), strings.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[7].Offset != 0 || entries[8].Generation != 0 {
		t.Errorf("entries = %v, want object 7 at 0 and object 8 at generation 0", entries)
	}
}
