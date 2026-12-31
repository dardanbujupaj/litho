package pdf

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// TestWriter_SharedContentIsParsedOnce checks that subsetting fonts and bounding
// the resolution of images do not parse a content stream again for each page
// that shows it with resources of its own, listed alone or in an array.
//
//nolint:paralleltest // runtime.MemStats counts the allocations of the whole process.
func TestWriter_SharedContentIsParsedOnce(t *testing.T) {
	ctx := context.Background()
	content := "BT /F 9 Tf (A) Tj ET\n" + strings.Repeat("1 2 3 4 re f\n", 2000)
	program := fontbuild.TrueType{
		PostScriptName: "T", Family: "T", Subfamily: "Regular", UnitsPerEm: 1000,
		Glyphs: []fontbuild.Glyph{{Name: "A", Unicode: 'A', Advance: 600}},
	}.Build()
	document := func(pages int) []byte {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"",
			streamObj("", []byte(content)),
			"<< /Type /Font /Subtype /TrueType /BaseFont /T /Encoding /WinAnsiEncoding /FontDescriptor 5 0 R >>",
			"<< /Type /FontDescriptor /FontName /T /Flags 32 /FontFile2 6 0 R >>",
			streamObj(fmt.Sprintf("/Length1 %d", len(program)), program),
		}
		var kids strings.Builder
		for i := range pages {
			contents := "3 0 R"
			if i%2 == 1 {
				contents = "[3 0 R]"
			}
			fmt.Fprintf(&kids, "%d 0 R ", len(objs)+1)
			objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Contents "+contents+" /Resources << /Font << /F 4 0 R >> >> >>")
		}
		objs[1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", pages, kids.String())
		return limitsPDF(objs...)
	}
	for _, tc := range []struct {
		name string
		opt  WriteOption
	}{
		{"font subsetting", WithFontSubsetting()},
		{"image resolution", WithMaxImageDPI(72)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allocated := func(pages int) int64 {
				data := document(pages)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				w := NewWriter(r)
				defer w.Close()
				if err := w.WriteTo(ctx, io.Discard, WithFullRewrite(), tc.opt); err != nil {
					t.Fatal(err)
				}
				runtime.ReadMemStats(&after)
				return int64(after.TotalAlloc - before.TotalAlloc)
			}
			const pages = 20
			few, many := allocated(2), allocated(2+pages)
			if many-few > pages*int64(len(content)) {
				t.Errorf("%d more pages take %d more bytes, for a content of %d", pages, many-few, len(content))
			}
		})
	}
}
