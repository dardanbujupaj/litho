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
		// step is how far apart the scan's chunks start.
		step int
		scan func(t *testing.T, data []byte) map[int]xref.XRefEntry
	}{
		{"rebuild", rebuildChunkSize, func(t *testing.T, data []byte) map[int]xref.XRefEntry {
			doc := &Document{r: bytes.NewReader(data), size: int64(len(data))}
			if err := doc.rebuildXRef(t.Context()); err != nil {
				t.Fatal(err)
			}
			return doc.xrefEntries
		}},
		{"augment", 256 * 1024, func(t *testing.T, data []byte) map[int]xref.XRefEntry {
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
			// The bytes after the header outlast the overlap of two chunks, or the
			// first chunk would take the whole file in.
			for at := tt.step - len(header) - 1; at <= tt.step+1; at++ {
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
