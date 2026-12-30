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
