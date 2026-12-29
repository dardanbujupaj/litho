package writer

import (
	"bytes"
	"runtime"
	"testing"
)

// TestDeflaterStateCoversACompressedStream measures what a [Deflater] holds
// once it has compressed streams, its output buffer aside, and fails when
// that passes [DeflaterState]. It runs alone, not in parallel, so that the
// heap it reads grows by its compressors only.
//
// # Corpus evidence
//
//   - probe, zlib: a writer at the default level holds 1,075,940 bytes with
//     Go 1.27 once it has compressed a stream, of one byte or of 4 MiB. It
//     holds 748,266 before its first block, when it only buffers its input.
func TestDeflaterStateCoversACompressedStream(t *testing.T) {
	const builds = 16
	for _, size := range []int{1, 300_000} {
		data := bytes.Repeat([]byte{'a'}, size)
		deflaters := make([]Deflater, builds)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		var charged int64
		for i := range deflaters {
			// Twice: a writer reset must hold no more than a new one.
			for range 2 {
				if _, err := deflaters[i].Deflate(data); err != nil {
					t.Fatal(err)
				}
			}
			charged += deflaters[i].Held()
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		runtime.KeepAlive(deflaters)
		if held := int64(after.HeapAlloc) - int64(before.HeapAlloc); held > charged {
			t.Errorf("%d compressors of %d bytes hold %d bytes, past the %d Held counts", builds, size, held, charged)
		} else {
			t.Logf("%d bytes held a compressor, %d counted", held/builds, charged/builds)
		}
	}
}
