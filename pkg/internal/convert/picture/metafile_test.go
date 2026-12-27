package picture

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// corpusMetafile reads a metafile of the litho/docx corpus's parts.
func corpusMetafile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "test", "integration", "corpus", "litho", "docx", "parts", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// compress returns data as a gzip file.
func compress(t testing.TB, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// plusOnly returns an EMF file of one EMF+ record alone: a header of a
// 10 by 10 millimetre frame, the comment, and the end.
func plusOnly() []byte {
	var b []byte
	for _, v := range []uint32{
		1, 88, 0, 0, 100, 100, 0, 0, 1000, 1000, 0x464D4520, 0x10000, 0, 3, 1, 0, 0, 0, 1000, 1000, 100, 100,
		70, 28, 16, 0x2B464D45, 0x4001, 12, 0,
		14, 20, 0, 16, 20,
	} {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return b
}

// kinds counts the paths and images of frags.
func kinds(frags []typeset.Fragment) (paths, images int) {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Group:
			p, i := kinds(v.Content)
			paths, images = paths+p, images+i
		case *typeset.Path:
			paths++
		case *typeset.Image:
			images++
		}
	}
	return paths, images
}

// TestConvert_DrawsAMetafileAsVectors checks an EMF and a WMF file, each
// as it is, gzip-compressed, and with bytes past the compressed member: one
// page the size the file states, its drawing paths under one Figure.
func TestConvert_DrawsAMetafileAsVectors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		w, h float64
	}{
		{"metafile-pictures/word/media/image1.emf", 226.77, 127.56},
		{"images-formats/word/media/image8.wmf", 10, 5},
	} {
		data := corpusMetafile(t, tc.name)
		for _, src := range [][]byte{data, compress(t, data), append(compress(t, data), "past the end"...)} {
			doc, err := convert(src, Options{})
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if len(doc.Pages) != 1 || len(doc.Structure.Kids) != 1 || doc.Structure.Kids[0].Role != "Figure" {
				t.Fatalf("%s: %d pages, want one with a Figure", tc.name, len(doc.Pages))
			}
			p := doc.Pages[0]
			if math.Abs(p.Width-tc.w) > 0.1 || math.Abs(p.Height-tc.h) > 0.1 || !p.Fitted {
				t.Errorf("%s: a page of %v by %v points, want %v by %v", tc.name, p.Width, p.Height, tc.w, tc.h)
			}
			if n, images := kinds(p.Content); n == 0 || images != 0 {
				t.Errorf("%s: %d paths and %d images, want paths alone", tc.name, n, images)
			}
		}
	}
}

// TestConvert_RefusesMetafiles checks the metafiles that fail: one that
// draws nothing because no record of it reads, one whose header does not,
// and a compressed one cut short, past the source cap once expanded, or
// compressed again.
func TestConvert_RefusesMetafiles(t *testing.T) {
	t.Parallel()
	emf := corpusMetafile(t, "images-formats/word/media/image7.emf")
	packed := compress(t, emf)
	for _, tc := range []struct {
		name string
		data []byte
		o    Options
		want error
		says string
	}{
		{"EMF+ alone", plusOnly(), Options{}, office.ErrMalformed, "EMF+"},
		{"no record past the header", emf[:binary.LittleEndian.Uint32(emf[4:])+9], Options{}, office.ErrMalformed, "record"},
		{"header cut", emf[:60], Options{}, office.ErrMalformed, "header"},
		{"compressed, cut", packed[:len(packed)-12], Options{}, office.ErrMalformed, "EMF"},
		{"compressed, past the source cap", packed, Options{MaxInputBytes: int64(len(emf)) - 1}, limits.ErrInputTooLarge, "exceeds"},
		{"compressed bomb", compress(t, slices.Concat(emf, make([]byte, limits.DefaultMaxConvertInputBytes))), Options{}, limits.ErrInputTooLarge, "exceeds"},
		{"compressed metafile compressed", compress(t, packed), Options{}, office.ErrMalformed, "gzip"},
	} {
		if _, err := convert(tc.data, tc.o); !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want %v saying %q", tc.name, err, tc.want, tc.says)
		}
	}
}

// TestConvert_HoldsAMetafileToTheMemoryBudget checks that the shapes of a
// metafile count against the conversion's memory budget as they are played,
// and end the conversion past it.
func TestConvert_HoldsAMetafileToTheMemoryBudget(t *testing.T) {
	t.Parallel()
	plus := plusOnly()
	data := slices.Clone(plus[:88])
	for range 20_000 {
		for _, v := range []uint32{43, 24, 0, 0, 50, 50} { // EMR_RECTANGLE
			data = binary.LittleEndian.AppendUint32(data, v)
		}
	}
	data = append(data, plus[len(plus)-20:]...)
	for budget, want := range map[int64]error{4 << 20: limits.ErrMemoryBudget, 64 << 20: nil} {
		ctx, _, end := limits.WithBudget(context.Background(), limits.WithDefaults(models.Limits{MaxConvertMemoryBytes: budget}))
		doc, err := Convert(ctx, bytes.NewReader(data), nil, Options{})
		if !errors.Is(err, want) {
			t.Errorf("a budget of %d bytes: %v, want %v", budget, err, want)
		}
		if want != nil {
			end()
			continue
		}
		if g := doc.Pages[0].Content[0].(*typeset.Group); len(g.Content) != 20_000 || g.Content[0].(*typeset.Path).Parent != doc.Structure.Kids[0] {
			t.Errorf("%d shapes, or not of the page's Figure", len(g.Content))
		}
		end()
	}
}

// TestConvert_ReadsACompressedSVG checks that an .svgz file converts as the
// SVG file it holds, whatever comes before its root and after its one gzip
// member.
func TestConvert_ReadsACompressedSVG(t *testing.T) {
	t.Parallel()
	const drawing = `<svg xmlns="http://www.w3.org/2000/svg" width="80" height="40"><title>A bar</title><rect width="40" height="40"/></svg>`
	for name, src := range map[string]string{
		"bare":                 drawing,
		"a declaration":        "\xef\xbb\xbf\r\n<?xml version=\"1.0\"?>" + drawing,
		"a licence":            "<!--" + strings.Repeat("licence ", 1000) + "-->" + drawing,
		"white space, a block": strings.Repeat(" ", compressedHeadBytes) + drawing,
	} {
		want, err := convert([]byte(src), Options{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, data := range [][]byte{compress(t, []byte(src)), append(compress(t, []byte(src)), "past the end"...)} {
			got, err := convert(data, Options{})
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			if !reflect.DeepEqual(got.Pages, want.Pages) || got.Metadata.Title != "A bar" {
				t.Errorf("%s: the compressed file's document is not the plain one's", name)
			}
		}
	}
}

// TestConvert_RefusesCompressedSVGs checks the .svgz files that fail: one
// cut short, one past the source cap or package svg's own once expanded,
// and compressed markup that is no SVG, of any size.
func TestConvert_RefusesCompressedSVGs(t *testing.T) {
	t.Parallel()
	const root = `<svg xmlns="http://www.w3.org/2000/svg" width="80" height="40">`
	packed := compress(t, []byte(root+"</svg>"))
	filler := strings.Repeat(" ", svg.MaxSourceBytes)
	for _, tc := range []struct {
		name string
		data []byte
		o    Options
		want error
		says string
	}{
		{"cut", packed[:len(packed)-8], Options{}, office.ErrMalformed, "gzip-compressed SVG"},
		{"past the source cap", compress(t, []byte(root+filler[:4096]+"</svg>")), Options{MaxInputBytes: 4096}, limits.ErrInputTooLarge, "SVG exceeds"},
		{"bomb", compress(t, []byte(root+filler)), Options{MaxInputBytes: 1 << 30}, limits.ErrInputTooLarge, "SVG exceeds 16777216 bytes"},
		{"HTML", compress(t, []byte("<html></html>")), Options{}, office.ErrMalformed, "gzip-compressed data"},
		{"HTML past the cap", compress(t, []byte("<html>"+filler)), Options{MaxInputBytes: 1 << 30}, office.ErrMalformed, "gzip-compressed data"},
		{"white space", compress(t, []byte(filler)), Options{}, office.ErrMalformed, "gzip-compressed data"},
		{"compressed twice", compress(t, packed), Options{}, office.ErrMalformed, "gzip-compressed data"},
		{"nothing", compress(t, nil), Options{}, office.ErrMalformed, "gzip-compressed data"},
	} {
		if _, err := convert(tc.data, tc.o); !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want %v saying %q", tc.name, err, tc.want, tc.says)
		}
	}
}
