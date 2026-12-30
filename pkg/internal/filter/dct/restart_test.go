package dct

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
)

// intervals is the image of the restart tests: grey, 64 by 64 pixels, with a
// restart marker after each row of its 8 rows of blocks.
const (
	intervalSide  = 64
	intervalBytes = intervalSide * 8
)

// intervalJPEG returns the JPEG of the restart tests and the offsets of its
// restart markers.
func intervalJPEG(t *testing.T) (data []byte, markers []int) {
	t.Helper()
	samples := make([]byte, intervalSide*intervalSide)
	for i := range samples {
		samples[i] = byte(i*i/97 + i%intervalSide*3)
	}
	data, err := Encode(context.Background(), samples, intervalSide, intervalSide, 1, EncodeOptions{Quality: 90, RestartInterval: intervalSide / 8})
	if err != nil {
		t.Fatal(err)
	}
	for p := bytes.Index(data, []byte{0xFF, 0xDA}); p+1 < len(data); p++ {
		if data[p] == 0xFF && data[p+1] >= 0xD0 && data[p+1] <= 0xD7 {
			markers = append(markers, p)
		}
	}
	if len(markers) != 7 {
		t.Fatalf("%d restart markers, want 7", len(markers))
	}
	return data, markers
}

// TestDecodeChecked_ResumesAtTheNextRestart damages one restart interval of a
// scan, or removes one or two with their markers, and requires every other
// interval where the whole image has it (T.81, F.1.2.3), the image reported
// partial, and the same rows from the row decoder and the reduced decoder.
func TestDecodeChecked_ResumesAtTheNextRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	data, m := intervalJPEG(t)
	whole, _, _, _, err := DecodeChecked(ctx, data, -1, 0, DefaultMaxSamples)
	if err != nil {
		t.Fatalf("the whole image: %v", err)
	}
	invalid := bytes.Clone(data)
	for p := m[1] + 2; p < m[2]; p++ {
		invalid[p] = 0xFE // no code of the tables is all ones
	}
	noMarkerEnds := bytes.Clone(data)
	noMarkerEnds[m[3]+1] = 0x00
	for _, tc := range []struct {
		name string
		data []byte
		// lost lists the intervals the damage takes.
		lost []int
	}{
		{"a code the tables lack", invalid, []int{2}},
		{"an interval cut short", slices.Concat(data[:m[1]+6], data[m[2]:]), []int{2}},
		{"an interval missing with its marker", slices.Concat(data[:m[1]], data[m[2]:]), []int{2}},
		{"two intervals missing with their markers", slices.Concat(data[:m[1]], data[m[3]:]), []int{2, 3}},
		{"an interval repeated", slices.Concat(data[:m[2]], data[m[1]:]), nil},
		{"a marker lost", noMarkerEnds, []int{4}},
	} {
		got, comps, w, h, err := DecodeChecked(ctx, tc.data, -1, 0, DefaultMaxSamples)
		if comps != 1 || w != intervalSide || h != intervalSide || errors.Is(err, ErrPartial) != (tc.lost != nil) {
			t.Fatalf("%s: %dx%d of %d components, %v", tc.name, w, h, comps, err)
		}
		for i := range 8 {
			same := bytes.Equal(got[i*intervalBytes:(i+1)*intervalBytes], whole[i*intervalBytes:(i+1)*intervalBytes])
			if same == slices.Contains(tc.lost, i) {
				t.Errorf("%s: interval %d as in the whole image: %v", tc.name, i, same)
			}
		}
		if plain, _, _, _, err := Decode(ctx, tc.data, -1, 0, DefaultMaxSamples); err != nil || !bytes.Equal(plain, got) {
			t.Errorf("%s: Decode returns other samples, or %v", tc.name, err)
		}
		rd, err := NewRowDecoder(ctx, tc.data, -1, 0)
		if err != nil {
			t.Fatal(err)
		}
		var rows []byte
		emit := func(_ int, row []byte) error {
			rows = append(rows, row...)
			return nil
		}
		if err := rd.Decode(ctx, emit); err != nil || !bytes.Equal(rows, got) {
			t.Errorf("%s: %d bytes by rows, %v; want those of Decode", tc.name, len(rows), err)
		}
		if rd, err = NewRowDecoder(ctx, tc.data, -1, 0); err != nil {
			t.Fatal(err)
		}
		rd.RefusePartial = true
		if err := rd.Decode(ctx, emit); errors.Is(err, ErrPartial) != (tc.lost != nil) {
			t.Errorf("%s: a row decoder that refuses a partial image returned %v", tc.name, err)
		}
	}
}

// TestDecodeChecked_ComponentWithoutScan reports partial an image whose data
// ends after the scan of its first component.
func TestDecodeChecked_ComponentWithoutScan(t *testing.T) {
	t.Parallel()

	data := encoded(t, 32, 32, false)
	sos := segment(t, data, 0xDA)
	one := slices.Concat(data[:sos], []byte{0xFF, 0xDA, 0, 8, 1, data[sos+5], data[sos+6], 0, 63, 0})
	one = append(one, bytes.Repeat([]byte{0}, 64)...)
	if _, _, _, _, err := DecodeChecked(context.Background(), append(one, 0xFF, 0xD9), -1, 0, DefaultMaxSamples); !errors.Is(err, ErrPartial) {
		t.Errorf("DecodeChecked = %v, want ErrPartial", err)
	}
}
