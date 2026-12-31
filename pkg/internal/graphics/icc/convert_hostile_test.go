package icc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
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

// TestToV2CountsSharedTagsOnce checks that a profile six of whose tags share one
// table, those of the three intents in both directions, converts, and that its
// tags still share it.
func TestToV2CountsSharedTagsOnce(t *testing.T) {
	table := mustParse(t, CMYKPrinterProfile()).tags["A2B0"]
	table = append(slices.Clone(table), make([]byte, 1<<20)...)
	const tags = 6
	start := 132 + 12*tags
	data := slices.Concat(CMYKPrinterProfile()[:128], binary.BigEndian.AppendUint32(nil, tags), make([]byte, 12*tags), table)
	data[8] = 4
	for i, sig := range []string{"A2B0", "A2B1", "A2B2", "B2A0", "B2A1", "B2A2"} {
		e := data[132+12*i:]
		copy(e, sig)
		binary.BigEndian.PutUint32(e[4:], uint32(start))
		binary.BigEndian.PutUint32(e[8:], uint32(len(table)))
	}
	binary.BigEndian.PutUint32(data, uint32(len(data)))
	out, err := ToV2(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > len(data)+4 {
		t.Errorf("ToV2 wrote %d bytes for a profile of %d", len(out), len(data))
	}
	for sig, tag := range mustParse(t, out).tags {
		if !bytes.Equal(tag, table) {
			t.Errorf("tag %q changed", sig)
		}
	}
}

// TestToV2ClampsDisplayWhite checks that a white past the range of an
// s15Fixed16Number, which a chromatic adaptation close to singular gives, is
// written as the nearest one the type holds.
func TestToV2ClampsDisplayWhite(t *testing.T) {
	const step = 1.0 / 65536
	data := buildProfile("GRAY", "XYZ ", 4, map[string][]byte{
		"wtpt": xyzType(0.9642, 1, 0.8249),
		"chad": append([]byte("sf32\x00\x00\x00\x00"), s15Bytes(step, 0, 0, 0, -step, 0, 0, 0, 1)...),
		"kTRC": gammaCurve(2.2),
	})
	out, err := ToV2(data)
	if err != nil {
		t.Fatal(err)
	}
	white, ok := mustParse(t, out).xyzTag("wtpt")
	if want := [3]float64{math.MaxInt32 / 65536.0, math.MinInt32 / 65536.0, white[2]}; !ok || white != want {
		t.Errorf("white is %v, want %v", white, want)
	}
}
