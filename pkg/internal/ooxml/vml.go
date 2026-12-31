package ooxml

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// VMLStyle is the CSS-like style attribute of a VML shape (ECMA-376 Part
// 4, 14.1.2.19 style): its declarations by lower-cased property name, the
// last one winning.
type VMLStyle map[string]string

// maxVMLDeclarations caps the names read from one style attribute that
// [vmlProperties] does not hold. Anti-DoS guard, not spec-mandated: no
// converter reads them, and a list of names a few bytes long would take
// many times its size as a map.
const maxVMLDeclarations = 256

// vmlProperties are the properties of a style attribute that VML names
// (Part 4, 14.1.2.19 style: a shape's, then a text box's, then a text
// path's) and those Office writes beside them. They are read whatever stands
// before them.
var vmlProperties = map[string]bool{
	"display": true, "flip": true, "height": true, "left": true,
	"margin-bottom": true, "margin-left": true, "margin-right": true, "margin-top": true,
	"mso-height-percent": true, "mso-height-relative": true, "mso-left-percent": true,
	"mso-position-horizontal": true, "mso-position-horizontal-relative": true,
	"mso-position-vertical": true, "mso-position-vertical-relative": true,
	"mso-top-percent": true, "mso-width-percent": true, "mso-width-relative": true,
	"mso-wrap-distance-bottom": true, "mso-wrap-distance-left": true,
	"mso-wrap-distance-right": true, "mso-wrap-distance-top": true,
	"mso-wrap-edited": true, "mso-wrap-style": true, "position": true, "rotation": true,
	"top": true, "visibility": true, "width": true, "z-index": true,

	"direction": true, "layout-flow": true, "mso-direction-alt": true,
	"mso-fit-shape-to-text": true, "mso-fit-text-to-shape": true, "mso-layout-flow-alt": true,
	"mso-next-textbox": true, "mso-rotate": true, "mso-text-scale": true, "v-text-anchor": true,

	"font": true, "font-family": true, "font-size": true, "font-style": true,
	"font-variant": true, "font-weight": true, "letter-spacing": true, "mso-text-shadow": true,
	"text-decoration": true, "v-rotate-letters": true, "v-same-letter-heights": true,
	"v-text-align": true, "v-text-kern": true, "v-text-reverse": true, "v-text-spacing": true,
	"v-text-spacing-mode": true,
}

// ParseVMLStyle parses a VML style attribute ("position:absolute;
// width:12pt", Part 4, 14.1.2.19). Once the style holds
// [maxVMLDeclarations] names, it takes a new one only from
// [vmlProperties].
func ParseVMLStyle(s string) VMLStyle {
	// A declaration has its colon; no VML style names more properties than
	// vmlProperties does.
	st := make(VMLStyle, min(strings.Count(s, ":"), len(vmlProperties)))
	for decl := range strings.SplitSeq(s, ";") {
		name, val, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if _, dup := st[name]; !dup && len(st) >= maxVMLDeclarations && !vmlProperties[name] {
			continue
		}
		st[name] = strings.TrimSpace(val)
	}
	return st
}

// Length returns the property name as a length in points: a CSS length
// with its unit, or a number in units of unit points each, the shape's
// coordinate units inside a group and pixels at the top level (Part 4,
// 14.1.2.19). It reports false for a property that is absent or does not
// parse.
func (s VMLStyle) Length(name string, unit float64) (float64, bool) {
	v, ok := s[name]
	if !ok {
		return 0, false
	}
	if num, ok := strings.CutSuffix(v, "px"); ok {
		v, unit = num, 0.75
	}
	return Measure(v, unit)
}

// VMLBehind is what the z-index of a VML shape behind the text, a negative
// number, falls short of the relativeHeight of the same drawing in
// DrawingML (ECMA-376 Part 1, 20.4.2.3 relativeHeight; Part 4, 14.1.2.19
// z-index).
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/behinddoc.docx, layout/tdf116256.docx,
//     layout/tdf116486.docx: Word writes a drawing of behindDoc 1 and
//     relativeHeight 251660288, 251694080 and 251672576 with VML fallbacks
//     of z-index -251656192, -251622400 and -251643904.
const VMLBehind = 503316480

// Transform returns the turn of a shape in degrees clockwise and its flips
// about the vertical and the horizontal axis (Part 4, 14.1.2.19), in the
// order [Transform2D] returns those of DrawingML: the shape is flipped, then
// turned. VML turns a shape first and flips it after, so under one flip its
// rotation turns the other way; two flips are half a turn, which leaves it as
// it is.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/dml-textshapeB.docx: of two connectors of
//     rotation 170, Word draws the one of flip y 10 degrees clockwise from
//     half a turn and the other 10 degrees counter-clockwise from it.
//   - openxmlsdk/docx
//     v2FxTestFiles/wordprocessing/footer_header/footer_header-odd.docx: in a
//     group of rotation 90 and flip x y, Word prints the text of an oval of
//     rotation 41366637fd, 631.2 degrees, and flip y level.
func (s VMLStyle) Transform() (rot float64, flipH, flipV bool) {
	rot = vmlAngle(s["rotation"])
	flipH, flipV = strings.Contains(s["flip"], "x"), strings.Contains(s["flip"], "y")
	if flipH != flipV {
		rot = -rot
	}
	return rot, flipH, flipV
}

// vmlAngle reads a VML angle (Part 4, 14.1.2.19 rotation, 14.1.2.5 angle) in
// degrees: a number of degrees, or of 1/65,536 of one with an fd suffix; 0
// when it does not parse.
func vmlAngle(s string) float64 {
	unit := 1.0
	v, fd := strings.CutSuffix(s, "fd")
	if fd {
		unit = 1.0 / 65536
	}
	deg, _ := Measure(v, unit)
	return deg
}

// vmlColors are the sixteen colour names of VML (Part 4, 14.1.2.19
// ST_ColorType, the HTML 4 names).
var vmlColors = map[string]uint32{
	"black": 0x000000, "silver": 0xC0C0C0, "gray": 0x808080, "white": 0xFFFFFF,
	"maroon": 0x800000, "red": 0xFF0000, "purple": 0x800080, "fuchsia": 0xFF00FF,
	"green": 0x008000, "lime": 0x00FF00, "olive": 0x808000, "yellow": 0xFFFF00,
	"navy": 0x000080, "blue": 0x0000FF, "teal": 0x008080, "aqua": 0x00FFFF,
}

// VMLColor parses a VML colour (Part 4, 14.1.2.19 fillcolor): "#rgb",
// "#rrggbb", "rgb(r,g,b)" of whole numbers to 255, or a colour name, an index
// in brackets that may follow ignored. A system colour or anything else that
// does not parse reports false.
func VMLColor(s string) (css.Color, bool) {
	s = strings.TrimSpace(s)
	if in, ok := strings.CutPrefix(s, "rgb("); ok {
		in, _, ok = strings.Cut(in, ")")
		parts := strings.Split(in, ",")
		if !ok || len(parts) != 3 {
			return css.Color{}, false
		}
		var c [3]float64
		for i, part := range parts {
			n, err := strconv.ParseUint(strings.TrimSpace(part), 10, 8)
			if err != nil {
				return css.Color{}, false
			}
			c[i] = float64(n) / 255
		}
		return css.Color{R: c[0], G: c[1], B: c[2], A: 1}, true
	}
	if i := strings.IndexByte(s, ' '); i >= 0 {
		s = s[:i]
	}
	if hex, ok := strings.CutPrefix(s, "#"); ok && len(hex) == 3 {
		s = "#" + string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	if strings.HasPrefix(s, "#") {
		return HexColor(s)
	}
	if v, ok := vmlColors[strings.ToLower(s)]; ok {
		return RGB(v), true
	}
	return css.Color{}, false
}

// VMLFraction parses a VML fraction (Part 4, 14.1.2.5 opacity): a number,
// a percentage, or a 16.16 fixed-point value with an f suffix ("32768f" is
// one half), clamped to [0, 1].
func VMLFraction(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	scale := 1.0
	switch {
	case strings.HasSuffix(s, "f"):
		s, scale = s[:len(s)-1], 1.0/65536
	case strings.HasSuffix(s, "%"):
		s, scale = s[:len(s)-1], 0.01
	}
	if s == "" { // an absent attribute: ParseFloat would allocate its error
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) {
		return 0, false
	}
	return max(0, min(1, v*scale)), true
}

// VMLPair parses a pair of numbers ("21600,21600", Part 4, 14.1.2.19
// coordsize and coordorigin). Each number is def when it is absent or does
// not read as a number, and is otherwise clamped to [maxLength] either side
// of zero.
func VMLPair(s string, def float64) (float64, float64) {
	a, b, _ := strings.Cut(s, ",")
	return vmlPairValue(a, def), vmlPairValue(b, def)
}

// vmlPairValue reads one number of a [VMLPair].
func vmlPairValue(s string, def float64) float64 {
	s = strings.TrimSpace(s)
	if s == "" { // an absent number: ParseFloat would allocate its error
		return def
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) {
		return def
	}
	return max(-maxLength, min(maxLength, v))
}
