package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"github.com/gotenberg/litho/pkg/pdf"
)

// stressPathPDF is the file name of a PDF of the stress corpus, which
// `corpus convert-one` renders ([renderStress]) where it converts the others.
const stressPathPDF = "index.pdf"

// Segments and curves of the paths of the path probes: each path is a kilobyte of
// PDF and up to twenty megabytes of content.
const (
	stressPathSegments = 1_500_000
	stressPathStrokes  = 1_000_000
	stressPathDashed   = 200_000
	stressPathCurves   = 50_000
)

// pathStressDocs returns the PDF files whose page is one path of very many
// segments, painted each way a page paints one.
func pathStressDocs() []stressDoc {
	doc := func(name string, content func() string) stressDoc {
		return stressDoc{"pdf-path-" + name, stressPathPDF, func(dir string) error {
			data, err := stressPathDoc(content())
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, stressPathPDF), data, 0o644) //nolint:gosec // testdata is world-readable
		}}
	}
	return []stressDoc{
		doc("fill", func() string { return stressZigzag(stressPathSegments) + "h f" }),
		doc("stroke", func() string { return stressZigzag(stressPathStrokes) + "S" }),
		doc("dashed", func() string { return "[1 1] 0 d " + stressZigzag(stressPathDashed) + "S" }),
		doc("clip", func() string { return stressZigzag(stressPathSegments) + "h W n 0 0 600 600 re f" }),
		doc("curves", func() string {
			// Curves whose control points lie far outside the page.
			const pair = "900000 400 -900000 200 600 301 c -900000 100 900000 500 0 300 c "
			return "[3 2] 0 d 0 300 m " + strings.Repeat(pair, stressPathCurves/2) + "S"
		}),
		doc("tiny-dashes", func() string {
			// Two trillion dashes, along one line.
			return "9 w [.0006 .0004] 0 d -999999999 300 m 999999999 310 l S"
		}),
	}
}

// stressZigzag returns a path of n segments up and down over the middle of the
// page, from its left to its right and back as often as it takes.
func stressZigzag(n int) string {
	var turn strings.Builder
	const points = 1000
	for i := range points {
		fmt.Fprintf(&turn, "%d.%d %d l ", 100+i*400/points, i%10, 200+i%2*200)
	}
	return "100 200 m " + strings.Repeat(turn.String(), n/points)
}

// stressPathDoc returns a PDF of one page of 600 by 600 points with content,
// deflated twice: a repeated content of megabytes takes a few hundred bytes.
func stressPathDoc(content string) ([]byte, error) {
	data := []byte(content)
	for range 2 {
		var z bytes.Buffer
		w, err := zlib.NewWriterLevel(&z, zlib.BestCompression)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		data = z.Bytes()
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var offsets []int
	for i, o := range []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 600 600]/Resources<<>>/Contents 4 0 R>>",
		fmt.Sprintf("<</Filter[/FlateDecode/FlateDecode]/Length %d>>stream\n%s\nendstream", len(data), data),
	} {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, at := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", at)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)
	return b.Bytes(), nil
}

// renderStress renders the pages of the PDF file at path at 72 dpi and returns how
// it ended: "drawn", "incomplete" when a page is drawn without some of its
// content or holds no ink, or "error".
func renderStress(ctx context.Context, path string) convertOneResult {
	fail := func(err error) convertOneResult {
		name := convertResultName(err)
		return convertOneResult{Result: name, Detail: err.Error()}
	}
	f, err := os.Open(path) //nolint:gosec // a fixture path
	if err != nil {
		return fail(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fail(err)
	}
	r, err := pdf.Open(ctx, f, info.Size())
	if err != nil {
		return fail(err)
	}
	defer r.Close()
	n, err := r.PageCount(ctx)
	if err != nil {
		return fail(err)
	}
	res := convertOneResult{Result: "drawn", Pages: n}
	for p := 1; p <= n; p++ {
		ink := 0.0
		report, err := r.RenderPageReport(ctx, p, func(img image.Image) error {
			ink = inkShare(img)
			return nil
		}, pdf.WithRenderDPI(72))
		if err != nil {
			return fail(err)
		}
		// No page of the corpus is blank, or black all over.
		if report.Skipped > 0 || ink == 0 || ink > 0.9 {
			res.Result = "incomplete"
			res.Detail = fmt.Sprintf("page %d: %d constructs left out, %.0f%% of the page dark", p, report.Skipped, ink*100)
			return res
		}
	}
	return res
}

// inkShare returns the share of the pixels of img darker than half.
func inkShare(img image.Image) float64 {
	b, dark := img.Bounds(), 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if v, _, _, _ := img.At(x, y).RGBA(); v < 0x8000 {
				dark++
			}
		}
	}
	return float64(dark) / float64(b.Dx()*b.Dy())
}
