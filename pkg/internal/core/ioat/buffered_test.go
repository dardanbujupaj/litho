package ioat

import (
	"bytes"
	"io"
	"testing"
)

// TestBufferedReadsWhatReadByteReads asserts that Buffered and Discard step
// through the bytes ReadByte returns, up to the limit, and that Buffered alone
// moves nothing.
func TestBufferedReadsWhatReadByteReads(t *testing.T) {
	data := make([]byte, 5000)
	for i := range data {
		data[i] = byte(i * 7)
	}
	for name, r := range map[string]*Reader{
		"file":   NewReader(bytes.NewReader(data), int64(len(data)), 3),
		"memory": NewBytesReader(data, 3),
	} {
		r.SetLimit(4000)
		var got []byte
		for {
			b, err := r.Buffered()
			if err == io.EOF {
				break
			}
			if err != nil || len(b) == 0 {
				t.Fatalf("%s: Buffered = %d bytes, %v; want at least one", name, len(b), err)
			}
			if again, _ := r.Buffered(); !bytes.Equal(again, b) || r.Position() != int64(3+len(got)) {
				t.Fatalf("%s: Buffered moved the reader to %d", name, r.Position())
			}
			n := min(len(b), 700)
			got = append(got, b[:n]...)
			r.Discard(n)
		}
		if !bytes.Equal(got, data[3:4000]) {
			t.Errorf("%s: read %d bytes, want the %d up to the limit", name, len(got), 3997)
		}
		r.ClearLimit()
		if c, err := r.ReadByte(); err != nil || c != data[4000] {
			t.Errorf("%s: ReadByte past the limit = %d, %v; want %d", name, c, err, data[4000])
		}
	}
}
