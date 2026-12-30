package mutations

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// TestRedactPageRegions_BlanksTheSoftMaskOfABlankedImage covers a 2x1 grey
// picture whose /SMask makes its left sample transparent, the shape a cover's
// lettering takes in pdfcpu WaldenFull.pdf. Kept as it was, the mask went on
// drawing that shape in the blank's black after the picture was cleared.
func TestRedactPageRegions_BlanksTheSoftMaskOfABlankedImage(t *testing.T) {
	samples := redactedSoftMask(t, "", []byte{0, 0x80})
	if !bytes.Equal(samples, []byte{0xff, 0x80}) {
		t.Errorf("mask samples = %v, want the covered one opaque and the other as it was", samples)
	}
}

// TestRedactPageRegions_KeepsTheOpacityUnderAGrayOutputIntent pins that the
// samples of a soft mask a redaction does not cover are written as they were:
// they are opacity (ISO 32000-1, 11.6.5.3), which the profile of the document's
// output intent does not describe.
func TestRedactPageRegions_KeepsTheOpacityUnderAGrayOutputIntent(t *testing.T) {
	intent := "/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1 /DestOutputProfile 9 0 R >>]"
	samples := redactedSoftMask(t, intent, []byte{200, 200})
	if !bytes.Equal(samples, []byte{0xff, 200}) {
		t.Errorf("mask samples = %v, want the covered one opaque and the other 200", samples)
	}
}

// linearGrayProfile builds a gray display profile whose component is the
// luminance, so sample 200 reads as sRGB 229.
func linearGrayProfile() []byte {
	white := binary.BigEndian.AppendUint32([]byte("XYZ \x00\x00\x00\x00"), 0xF6D6)
	white = binary.BigEndian.AppendUint32(white, 0x10000)
	white = binary.BigEndian.AppendUint32(white, 0xD32D)
	curve := []byte("curv\x00\x00\x00\x00\x00\x00\x00\x00")
	out := make([]byte, 128)
	out[8] = 2
	copy(out[12:], "mntrGRAYXYZ ")
	copy(out[36:], "acsp")
	copy(out[68:], white[8:])
	const body = 128 + 4 + 2*12
	out = binary.BigEndian.AppendUint32(out, 2)
	for _, tag := range []struct {
		sig      string
		off, len int
	}{{"wtpt", body, len(white)}, {"kTRC", body + len(white), len(curve)}} {
		out = append(out, tag.sig...)
		out = binary.BigEndian.AppendUint32(out, uint32(tag.off))
		out = binary.BigEndian.AppendUint32(out, uint32(tag.len))
	}
	out = append(append(out, white...), curve...)
	binary.BigEndian.PutUint32(out, uint32(len(out)))
	return out
}

// redactedSoftMask redacts the left half of a 2x1 gray picture whose /SMask
// holds opacity, and returns the samples of the mask written in its place.
// catalogExtra goes into the document catalog, and object 9 is [linearGrayProfile].
func redactedSoftMask(t *testing.T, catalogExtra string, opacity []byte) []byte {
	t.Helper()
	ctx := context.Background()
	profile := linearGrayProfile()
	body := "q 200 0 0 100 50 600 cm /Im1 Do Q"
	data := []byte("%PDF-1.7\n" +
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R " + catalogExtra + " >>\nendobj\n" +
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n" +
		"5 0 obj\n<< /XObject << /Im1 7 0 R >> >>\nendobj\n" +
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources 5 0 R /Contents 6 0 R >>\nendobj\n" +
		"6 0 obj\n<< /Length " + strconv.Itoa(len(body)) + " >>\nstream\n" + body + "\nendstream\nendobj\n" +
		"7 0 obj\n<< /Type /XObject /Subtype /Image /Width 2 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /SMask 8 0 R /Length 2 >>\nstream\n\x80\x80\nendstream\nendobj\n" +
		"8 0 obj\n<< /Type /XObject /Subtype /Image /Width 2 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 2 >>\nstream\n" + string(opacity) + "\nendstream\nendobj\n" +
		fmt.Sprintf("9 0 obj\n<< /N 1 /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(profile), profile) +
		"trailer\n<< /Size 10 /Root 1 0 R >>\n%%EOF\n")
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil || len(pages) == 0 {
		t.Fatalf("ResolvePages: %v (%d pages)", err, len(pages))
	}
	alloc := writer.NewObjAllocator(20)

	// Covers the left sample's centre at (100,650) alone.
	if _, err := RedactPageRegions(ctx, alloc, doc, pages[0], [][4]float64{{40, 590, 140, 710}}); err != nil {
		t.Fatalf("RedactPageRegions: %v", err)
	}
	replaced, ok := alloc.Pending()[7].(ast.PdfStream)
	if !ok {
		t.Fatalf("object 7 = %T, want the blanked image", alloc.Pending()[7])
	}
	ref, ok := replaced.Dict["SMask"].(ast.PdfIndirectRef)
	if !ok || ref.ObjectNum == 8 {
		t.Fatalf("SMask = %v, want a new mask object", replaced.Dict["SMask"])
	}
	if _, edited := alloc.Pending()[8]; edited {
		t.Error("the source mask was edited in place; another picture may share it")
	}
	mask, ok := alloc.Pending()[ref.ObjectNum].(ast.PdfStream)
	if !ok {
		t.Fatalf("mask %d = %T, want a stream", ref.ObjectNum, alloc.Pending()[ref.ObjectNum])
	}
	raw, err := mask.Bytes(ctx)
	if err != nil {
		t.Fatalf("reading the mask: %v", err)
	}
	zr, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("opening the mask: %v", err)
	}
	defer func() { _ = zr.Close() }()
	samples, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("decompressing the mask: %v", err)
	}
	return samples
}
