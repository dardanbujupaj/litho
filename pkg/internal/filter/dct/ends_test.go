package dct

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"testing"
)

// TestEndsEarly checks what is reported of a file cut at each place a cut can
// fall, and that the reduced decode reports the same.
func TestEndsEarly(t *testing.T) {
	t.Parallel()
	progressive, err := os.ReadFile("testdata/progressive.jpg")
	if err != nil {
		t.Fatal(err)
	}
	colour := encoded(t, 200, 120, false)
	interval, markers := intervalJPEG(t)
	sos := segment(t, colour, 0xDA)
	// An application segment holding a whole JPEG, as EXIF holds a thumbnail.
	thumb := encoded(t, 8, 8, true)
	app1 := slices.Concat([]byte{0xFF, 0xE1, byte((len(thumb) + 2) >> 8), byte(len(thumb) + 2)}, thumb)
	withThumb := slices.Concat(colour[:2], app1, colour[2:])
	cut := func(data []byte, n int) []byte { return data[:len(data)-n] }
	for _, tc := range []struct {
		name string
		data []byte
		want bool
		// unread marks data the reduced decode fails on.
		unread bool
	}{
		{"a whole image", colour, false, false},
		{"a whole progressive image", progressive, false, false},
		{"bytes past the end", slices.Concat(colour, make([]byte, 100)), false, false},
		{"half the scan", cut(colour, (len(colour)-sos)/2), true, false},
		{"a few bytes of the scan missing", cut(colour, 12), true, false},
		{"the end marker alone missing", cut(colour, 2), false, false},
		{"half the scan, under a thumbnail with its own end marker", cut(withThumb, (len(colour)-sos)/2), true, false},
		{"whole restart intervals missing", interval[:markers[4]], true, false},
		{"half of a progressive image", cut(progressive, len(progressive)/2), true, false},
		{"cut before the scan", colour[:sos], true, true},
		{"cut in a header", colour[:20], true, true},
	} {
		got, err := EndsEarly(context.Background(), tc.data)
		if err != nil || got != tc.want {
			t.Errorf("%s: %v, %v, want %v", tc.name, got, err, tc.want)
		}
		dc, err := DecodeDC(context.Background(), tc.data, -1, DefaultMaxSamples)
		if tc.unread != (err != nil) || err == nil && dc.Partial != tc.want {
			t.Errorf("%s: the reduced decode reports %v, %v", tc.name, dc.Partial, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	big := encoded(t, 8*ctxBlocks, 16, true)
	if _, err := EndsEarly(ctx, cut(big, 2)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// FuzzEndsEarly checks on any data that it ends without a panic, and that data
// without an end-of-image marker which decodes is reported as the full decode
// reports it.
func FuzzEndsEarly(f *testing.F) {
	for _, name := range []string{"progressive", "restart", "cmyk_adobe"} {
		data, err := os.ReadFile("testdata/" + name + ".jpg")
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
		f.Add(data[:len(data)-2])
		f.Add(data[:len(data)*2/3])
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := EndsEarly(context.Background(), data)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, endOfImage) {
			return
		}
		_, _, _, _, err = DecodeChecked(context.Background(), data, -1, 0, fuzzSmallSamples)
		if partial := errors.Is(err, ErrPartial); (partial || err == nil) && got != partial {
			t.Fatalf("EndsEarly = %v, DecodeChecked = %v", got, err)
		}
	})
}
