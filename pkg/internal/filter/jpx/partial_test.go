package jpx

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// readTestdata returns the test codestream name.
func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// withoutTile returns codestream b without the tile-parts of tile index.
func withoutTile(t *testing.T, b []byte, index int) []byte {
	t.Helper()
	sot := []byte{markerSOT >> 8, markerSOT & 0xFF, 0, 10}
	off := bytes.Index(b, sot)
	out := slices.Clone(b[:off])
	for bytes.HasPrefix(b[off:], sot) {
		length := int(binary.BigEndian.Uint32(b[off+6:]))
		if length == 0 {
			t.Fatal("a tile-part without a length")
		}
		if int(binary.BigEndian.Uint16(b[off+4:])) != index {
			out = append(out, b[off:off+length]...)
		}
		off += length
	}
	return append(out, b[off:]...)
}

// TestRenderChecked_DataCutShort renders every test codestream cut at a run of
// lengths. Without the EOC marker alone it renders whole, with no error. Cut
// earlier it gives samples for the whole image with ErrPartial, or is refused
// when no coded data arrived.
func TestRenderChecked_DataCutShort(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	conv := func(v int32, _ int, _ bool) byte { return byte(v) }
	render := func(data []byte) ([]byte, error) {
		img, err := Describe(data, DefaultMaxSamples)
		if err != nil {
			return nil, err
		}
		if img.Cut() != !bytes.HasSuffix(data, []byte{0xFF, 0xD9}) {
			t.Errorf("Cut = %v for %d bytes", img.Cut(), len(data))
		}
		chs, err := img.Channels()
		if err != nil {
			return nil, err
		}
		return img.RenderChecked(ctx, chs, conv)
	}
	paths, err := filepath.Glob("testdata/*.j2k")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no test codestreams: %v", err)
	}
	for _, path := range paths {
		data := readTestdata(t, filepath.Base(path))
		want, err := render(data)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if got, err := render(data[:len(data)-2]); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s without its EOC marker: %d bytes, %v; want the whole image", path, len(got), err)
		}
		coded := bytes.Index(data, []byte{markerSOD >> 8, markerSOD & 0xFF}) + 2
		for n := len(data) - 12; n > 0; n -= max(1, len(data)/60) {
			got, err := render(data[:n])
			switch {
			case n <= coded && !errors.Is(err, ErrMalformed):
				t.Errorf("%s cut to %d bytes: %v, want %v", path, n, err, ErrMalformed)
			case n > coded && (len(got) != len(want) || !errors.Is(err, ErrPartial)):
				t.Errorf("%s cut to %d bytes: %d samples, %v; want %d with %v", path, n, len(got), err, len(want), ErrPartial)
			}
		}
	}
}

// TestRenderChecked_NamesPartialTiles renders tiles that lack coded data: one
// that ends inside its last packet, one no tile-part carries, and one whose
// segmentation symbols come out wrong. RenderChecked returns the samples Render
// does with ErrPartial, the same on one worker and on several, and no error for
// any whole codestream.
func TestRenderChecked_NamesPartialTiles(t *testing.T) {
	cut := slices.Clone(annexJ10[:96])
	binary.BigEndian.PutUint32(cut[74:], 28)
	cut = append(cut, 0xFF, 0xD9)
	corrupt := readTestdata(t, "segsym.j2k")
	for i := len(corrupt) * 3 / 4; i < len(corrupt)*3/4+8; i++ {
		corrupt[i] ^= 0x15
	}
	cases := map[string]struct {
		data []byte
		want string
	}{
		"cut inside its last packet": {cut, ErrPartial.Error() + ": 1 of 1 tiles"},
		"a tile missing":             {withoutTile(t, readTestdata(t, "tiles_sop_eph.j2k"), 1), ErrPartial.Error() + ": 1 of 4 tiles"},
		"corrupt code-blocks":        {corrupt, ErrPartial.Error() + ": 1 of 1 tiles"},
	}
	whole, err := filepath.Glob("testdata/*.j2k")
	if err != nil || len(whole) == 0 {
		t.Fatalf("no test codestreams: %v", err)
	}
	for _, path := range whole {
		cases[path] = struct {
			data []byte
			want string
		}{data: readTestdata(t, filepath.Base(path))}
	}
	conv := func(v int32, _ int, _ bool) byte { return byte(v) }
	for name, tc := range cases {
		img, err := Describe(tc.data, DefaultMaxSamples)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		chs, err := img.Channels()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want, err := img.Render(context.Background(), chs, conv)
		if err != nil {
			t.Fatalf("%s: Render: %v", name, err)
		}
		for _, workers := range []int32{1, 3} {
			forcedWorkers.Store(workers)
			got, err := img.RenderChecked(context.Background(), chs, conv)
			forcedWorkers.Store(0)
			if !bytes.Equal(got, want) {
				t.Errorf("%s on %d workers: the samples differ from Render's", name, workers)
			}
			if tc.want == "" && err != nil || tc.want != "" && (!errors.Is(err, ErrPartial) || err.Error() != tc.want) {
				t.Errorf("%s on %d workers: %v, want %q", name, workers, err, tc.want)
			}
		}
	}
}
