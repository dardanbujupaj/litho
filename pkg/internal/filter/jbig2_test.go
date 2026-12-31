package filter

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/plugins"
)

// TestDecodeJBIG2_ISO32000Example decodes the JBIG2Decode example of ISO
// 32000-1, 7.4.7 through the filter, its symbol dictionary coming from the
// JBIG2Globals stream, and checks the output is the decoded page inverted:
// JBIG2 foreground is 1, and the filter delivers it as the 0 a DeviceGray
// image paints black.
func TestDecodeJBIG2_ISO32000Example(t *testing.T) {
	t.Parallel()

	page, errP := os.ReadFile("jbig2/testdata/iso32000_jbig2_page.jb2")
	globals, errG := os.ReadFile("jbig2/testdata/iso32000_jbig2_globals.jb2")
	golden, errW := os.ReadFile("jbig2/testdata/iso32000_jbig2.pbm")
	if errP != nil || errG != nil || errW != nil {
		t.Fatalf("reading the example: %v %v %v", errP, errG, errW)
	}
	header := len("P4\n52 66\n")
	want := make([]byte, len(golden)-header)
	for i, b := range golden[header:] {
		want[i] = ^b
	}

	parms := ast.PdfDict{"JBIG2Globals": ast.NewStream(ast.PdfDict{}, globals)}
	got, err := decodeJBIG2(context.Background(), page, parms, limits.Default())
	if err != nil {
		t.Fatalf("decodeJBIG2: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("output differs from the inverted golden page")
	}

	// Without its globals the page refers to a symbol dictionary it does not
	// hold, which is malformed rather than unsupported.
	if _, err := decodeJBIG2(context.Background(), page, nil, limits.Default()); err == nil || errors.Is(err, ErrUnsupportedFilter) {
		t.Errorf("page without its globals: err = %v, want a decoding error that is not ErrUnsupportedFilter", err)
	}
}

// TestDecodeJBIG2_Refusals pins which failures the pipeline treats as an
// unsupported filter (skipped by [DecodeStreamChecked]) and which as errors.
func TestDecodeJBIG2_Refusals(t *testing.T) {
	t.Parallel()

	// A page information segment followed by an extension segment flagged
	// necessary (T.88, 7.4.14), which no decoder can be expected to know.
	page := binary.BigEndian.AppendUint32(nil, 0)
	page = append(page, 48, 0, 1)
	page = binary.BigEndian.AppendUint32(page, 19)
	page = append(page, 0, 0, 0, 8, 0, 0, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	ext := binary.BigEndian.AppendUint32(nil, 1)
	ext = append(ext, 62, 0, 1)
	ext = binary.BigEndian.AppendUint32(ext, 4)
	ext = append(ext, 0xA0, 0, 0, 1)

	if _, err := decodeJBIG2(context.Background(), append(page, ext...), nil, limits.Default()); !errors.Is(err, ErrUnsupportedFilter) {
		t.Errorf("necessary extension: err = %v, want ErrUnsupportedFilter", err)
	}
	if _, err := decodeJBIG2(context.Background(), []byte{0x00, 0x01, 0x02, 0x03}, nil, limits.Default()); err == nil || errors.Is(err, ErrUnsupportedFilter) {
		t.Errorf("corrupt data: err = %v, want a decoding error that is not ErrUnsupportedFilter", err)
	}
}

// TestDecodeStreamReport_JBIG2GlobalsDefect pins that a defect of the data
// that encodes a JBIG2Globals stream is one of the image that reads it: the
// image decodes from the segments the damage left and the report names the
// filter, and a decoder that refuses salvaged data refuses the image, whether
// the built-in decoder or a plugin reads it.
func TestDecodeStreamReport_JBIG2GlobalsDefect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	page, errP := os.ReadFile("jbig2/testdata/iso32000_jbig2_page.jb2")
	globals, errG := os.ReadFile("jbig2/testdata/iso32000_jbig2_globals.jb2")
	if errP != nil || errG != nil {
		t.Fatalf("reading the example: %v %v", errP, errG)
	}
	image := func(filter ast.PdfName, data []byte) ast.PdfStream {
		return ast.NewStream(ast.PdfDict{
			"Filter":      ast.PdfName("JBIG2Decode"),
			"DecodeParms": ast.PdfDict{"JBIG2Globals": ast.NewStream(ast.PdfDict{"Filter": filter}, data)},
		}, page)
	}
	z := zlibCompress(globals)
	want, err := DecodeStream(ctx, image("FlateDecode", z))
	if err != nil {
		t.Fatal(err)
	}
	names := []ast.PdfName{"JBIG2Decode"}
	for name, d := range map[string]*Decoder{
		"built-in": NewDecoder(nil, limits.Default()),
		"plugin":   NewDecoder([]plugins.FilterDecoder{jbig2Plugin{}}, limits.Default()),
	} {
		for _, tc := range []struct {
			name   string
			stream ast.PdfStream
			report DecodeReport
		}{
			{"sound", image("FlateDecode", z), DecodeReport{}},
			{"checksum missing", image("FlateDecode", z[:len(z)-4]), DecodeReport{Salvaged: names}},
			{"damaged after the segments", image("ASCIIHexDecode", []byte(hexOf(globals)+"?")), DecodeReport{Damaged: names}},
		} {
			got, report, err := d.DecodeStreamReport(ctx, tc.stream)
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("%s, %s: %d bytes, %v; want the image of the sound globals", name, tc.name, len(got), err)
			}
			if !reflect.DeepEqual(report, tc.report) {
				t.Errorf("%s, %s: report %+v, want %+v", name, tc.name, report, tc.report)
			}
			if _, err := d.RefuseSalvaged().DecodeStream(ctx, tc.stream); errors.Is(err, ErrSalvagedStream) == tc.report.Clean() {
				t.Errorf("%s, %s: a decoder that refuses salvaged data returned %v", name, tc.name, err)
			}
		}
	}
}

// jbig2Plugin decodes JBIG2Decode data as the built-in decoder does.
type jbig2Plugin struct{}

func (jbig2Plugin) FilterName() string { return "JBIG2Decode" }

func (jbig2Plugin) Decode(data []byte, parms map[string]any) ([]byte, error) {
	globals, _ := parms["JBIG2Globals"].([]byte)
	return decodeJBIG2(context.Background(), data, ast.PdfDict{"JBIG2Globals": ast.NewStream(ast.PdfDict{}, globals)}, limits.Default())
}
