package ooxml

import (
	"strings"
	"testing"
)

// TestPictureFormat_SVGBehindALongComment tells an SVG picture that opens with
// a licence, without an XML declaration.
func TestPictureFormat_SVGBehindALongComment(t *testing.T) {
	t.Parallel()
	svg := "<!--" + strings.Repeat(" licence", 1000) + `--><svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`
	if got := PictureFormat([]byte(svg)); got != "svg" {
		t.Errorf("format %q, want svg", got)
	}
}

// TestPictureFormat_TellsMarkupByItsRoot tells an SVG picture in UTF-16, and
// takes no other XML for one.
func TestPictureFormat_TellsMarkupByItsRoot(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`<?xml version="1.0" encoding="UTF-16"?><svg/>`: "svg",
		`<?xml version="1.0"?><html/>`:                  "",
	} {
		wide := []byte{0xFF, 0xFE}
		for _, c := range []byte(in) {
			wide = append(wide, c, 0)
		}
		for _, data := range [][]byte{[]byte(in), wide} {
			if got := PictureFormat(data); got != want {
				t.Errorf("format of %q %q, want %q", data, got, want)
			}
		}
	}
}
