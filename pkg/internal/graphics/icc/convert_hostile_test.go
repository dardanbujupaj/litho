package icc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"testing"
)

// overlappingTags is a version 4 profile of n tags over one run of size bytes,
// each starting eight bytes past the one before it.
func overlappingTags(n, size int) []byte {
	tags := make(map[string][]byte, n)
	for i := range n {
		tags[fmt.Sprintf("t%03d", i)] = make([]byte, 8)
	}
	p := buildClassProfile("prtr", "CMYK", "Lab ", 4, tags)
	start := len(p)
	for i := range (size + 8*n) / 8 {
		p = binary.BigEndian.AppendUint32(append(p, "text"...), uint32(i))
	}
	for i := range n {
		e := p[132+12*i:]
		binary.BigEndian.PutUint32(e[4:], uint32(start+8*i))
		binary.BigEndian.PutUint32(e[8:], uint32(size))
	}
	binary.BigEndian.PutUint32(p, uint32(len(p)))
	return p
}

// TestToV2BoundsItsOutput checks that a small profile whose tag table asks for
// a large one is refused: tags that overlap, copied once each, and parametric
// curves of a few bytes, each sampled at up to 65,536 inputs.
func TestToV2BoundsItsOutput(t *testing.T) {
	curves := make(map[string][]byte)
	for i := range 200 {
		curves[fmt.Sprintf("c%03d", i)] = paraCurve(0, 0.1+float64(i)/1000)
	}
	for name, data := range map[string][]byte{
		"overlapping tags":  overlappingTags(200, 1<<16),
		"parametric curves": buildClassProfile("prtr", "CMYK", "Lab ", 4, curves),
	} {
		t.Run(name, func(t *testing.T) {
			out, err := ToV2(data)
			if !errors.Is(err, ErrLimit) {
				t.Fatalf("ToV2 of %d bytes gives %d bytes and error %v, want ErrLimit", len(data), len(out), err)
			}
		})
	}
}

// TestToV2KeepsSharedTags checks that tags sharing one table, as the three
// intents of a profile do, stay within the bound.
func TestToV2KeepsSharedTags(t *testing.T) {
	data := CMYKPrinterProfile()
	data[8] = 4
	out, err := ToV2(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > len(data) {
		t.Errorf("ToV2 wrote %d bytes for a profile of %d", len(out), len(data))
	}
}
