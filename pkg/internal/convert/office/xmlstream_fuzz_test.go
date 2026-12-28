package office

import (
	"bytes"
	"encoding/xml"
	"testing"
)

func FuzzTokenReader(f *testing.F) {
	f.Add([]byte(`<?xml version="1.0"?><a x="1"><b>text</b><!-- c --></a>`))
	f.Add([]byte(`<a><b>tex`))
	f.Fuzz(func(t *testing.T, data []byte) {
		in := NewTokenReader(bytes.NewReader(data), nil)
		d := xml.NewDecoder(in)
		for {
			if _, err := d.RawToken(); err != nil {
				return
			}
			if in.since > in.room {
				t.Fatalf("a token of %d bytes in room for %d", in.since, in.room)
			}
			in.Mark()
		}
	})
}
