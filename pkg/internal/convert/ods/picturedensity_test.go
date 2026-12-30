package ods

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
)

// TestRead_CropAtTheStatedDensity checks that the insets of fo:clip are taken
// in the size a picture has at the density its file states: 0.25 inch off each
// side of a picture of 300 pixels at 300 to the inch leaves half an inch of it,
// where the same pixels at 96 to the inch, stated by none, leave 2.625.
func TestRead_CropAtTheStatedDensity(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 300, 150))); err != nil {
		t.Fatal(err)
	}
	plain := buf.Bytes()
	// A pHYs chunk after the signature and the 25 bytes of IHDR (PNG 1.2,
	// 4.2.4.2): 11,811 pixels a metre, 300 to the inch.
	chunk := append([]byte("pHYs"), 0, 0, 0x2E, 0x23, 0, 0, 0x2E, 0x23, 1)
	dense := append([]byte(nil), plain[:33]...)
	dense = binary.BigEndian.AppendUint32(dense, 9)
	dense = append(dense, chunk...)
	dense = binary.BigEndian.AppendUint32(dense, crc32.ChecksumIEEE(chunk))
	dense = append(dense, plain[33:]...)
	for _, tc := range []struct {
		name          string
		data          []byte
		width, height float64
	}{{"300 to the inch", dense, 36, 36}, {"none stated", plain, 189, 112.5}} {
		doc, _ := read(t, flat{
			auto: `<style:style style:name="gr" style:family="graphic"><style:graphic-properties fo:clip="rect(0in, 0.25in, 0in, 0.25in)"/></style:style>`,
			body: table("S", `<table:table-row><table:table-cell><draw:frame draw:style-name="gr" svg:width="1in" svg:height="0.5in"><draw:image><office:binary-data>`+
				base64.StdEncoding.EncodeToString(tc.data)+`</office:binary-data></draw:image></draw:frame></table:table-cell></table:table-row>`),
		}.bytes())
		ds := doc.Sheets[0].Drawings
		if len(ds) != 1 || ds[0].Picture == nil {
			t.Fatalf("%s: drawings %+v, want the picture", tc.name, ds)
		}
		if p := ds[0].Picture; p.Width < tc.width-0.01 || p.Width > tc.width+0.01 || p.Height < tc.height-0.01 || p.Height > tc.height+0.01 {
			t.Errorf("%s: %v by %v points left, want %v by %v", tc.name, p.Width, p.Height, tc.width, tc.height)
		}
	}
}
