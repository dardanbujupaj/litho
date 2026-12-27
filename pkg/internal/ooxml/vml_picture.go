package ooxml

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// VMLPicture reads a v:imagedata (ECMA-376 Part 4, 14.1.2.11): the
// relationship of its picture (r:id, or the o:relid Excel and PowerPoint
// write), the share of the picture cut off each side (cropleft, croptop,
// cropright, cropbottom, negative for blank room) and its brightness and
// contrast (blacklevel and gain). A nil img names no picture.
func VMLPicture(img *Element) PictureRef {
	var ref PictureRef
	id, ok := img.AttrNS(NSR, "id")
	if !ok {
		id, _ = img.AttrNS(NSO, "relid")
	}
	ref.Embed = id
	for side, name := range map[css.Side]string{css.Left: "cropleft", css.Top: "croptop", css.Right: "cropright", css.Bottom: "cropbottom"} {
		if v, ok := vmlNumber(img, name); ok {
			ref.Crop[side] = max(-1, min(v, 1))
		}
	}
	if g, ok := vmlNumber(img, "gain"); ok {
		ref.Contrast = max(-1, min(g-1, 1))
	}
	if bl, ok := vmlNumber(img, "blacklevel"); ok {
		ref.Bright = max(-1, min(2*bl, 1))
	}
	return ref
}

// vmlNumber reads the attribute name of e as a number, or as a count of
// 65536ths with an f suffix, of either sign; false when it is absent or
// does not read.
func vmlNumber(e *Element, name string) (float64, bool) {
	v := strings.TrimSpace(attrOr(e, name))
	if v == "" {
		return 0, false
	}
	f, ok := Measure(strings.TrimSuffix(v, "f"), 1)
	if ok && strings.HasSuffix(v, "f") {
		f /= 65536
	}
	return f, ok && numeric.Finite(f)
}

// VMLAlt returns what the VML shape sp of a picture says of itself for a
// reader who cannot see it: its alt attribute, else its v:imagedata's
// o:title, in the Office namespace (ECMA-376 Part 4, 19.1.2, the VML
// elements), "" for neither.
func VMLAlt(sp *Element) string {
	if alt := strings.TrimSpace(attrOr(sp, "alt")); alt != "" {
		return alt
	}
	title, _ := sp.Child(NSV, "imagedata").AttrNS(NSO, "title")
	return strings.TrimSpace(title)
}
