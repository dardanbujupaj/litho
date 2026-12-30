package metafile

import (
	"encoding/binary"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// The mapping modes ([MS-EMF] 2.1.21, [MS-WMF] 2.1.1.16).
const (
	mmText        = 1
	mmLoMetric    = 2
	mmHiMetric    = 3
	mmLoEnglish   = 4
	mmHiEnglish   = 5
	mmTwips       = 6
	mmIsotropic   = 7
	mmAnisotropic = 8
)

// The background modes ([MS-EMF] 2.1.4).
const (
	bkTransparent = 1
	bkOpaque      = 2
)

// The text alignment flags ([MS-EMF] 2.1.32, [MS-WMF] 2.1.2.3).
const (
	taUpdateCP = 0x0001
	taRight    = 0x0002
	taCenter   = 0x0006
	taBottom   = 0x0008
	taBaseline = 0x0018
)

// The arc directions ([MS-EMF] 2.1.2).
const (
	adCounterClockwise = 1
	adClockwise        = 2
)

// The graphics modes ([MS-EMF] 2.1.16).
const gmAdvanced = 2

// r2Nop is the binary raster operation that leaves the destination as it
// is ([MS-WMF] 2.1.1.4): a pen or brush drawn under it paints nothing.
const r2Nop = 11

// r2CopyPen is the binary raster operation that paints the pen or brush
// over the destination, the default.
const r2CopyPen = 13

// paletteIndex is the high byte of a ColorRef whose low 16 bits index the
// selected palette, as GDI's PALETTEINDEX macro writes one.
const paletteIndex = 1

// color returns the colour of a ColorRef ([MS-WMF] 2.2.2.8): red, green
// and blue in its low three bytes, or an entry of the selected palette. An
// index the palette does not hold draws black, with a warning.
func (p *player) color(v uint32) typeset.Color {
	if v>>24 == paletteIndex {
		i := int(v & 0xFFFF) // fits int: 16 bits
		if 4*i+4 <= len(p.dc.palette) {
			return colorRef(binary.LittleEndian.Uint32(p.dc.palette[4*i:]))
		}
		p.approximated("a colour the selected palette does not hold is drawn black")
		return typeset.Black
	}
	return colorRef(v)
}

// colorRef returns the colour of the low three bytes of v: red, green,
// blue.
func colorRef(v uint32) typeset.Color {
	return typeset.Color{
		R: float64(v&0xFF) / 255,
		G: float64(v>>8&0xFF) / 255,
		B: float64(v>>16&0xFF) / 255,
		A: 1,
	}
}

// pen is a pen object ([MS-EMF] 2.2.19 LogPen, 2.2.20 LogPenEx).
type pen struct {
	style uint32
	// width is in logical units; 0 draws one device pixel wide.
	width float64
	color typeset.Color
	// dash is a user style's dash array, in logical units.
	dash []float64
	// hatch is the pen's hatch in its color, nil for a pen of one colour.
	hatch *uint32
}

// The pen styles ([MS-EMF] 2.1.25).
const (
	psSolid      = 0
	psDash       = 1
	psDot        = 2
	psDashDot    = 3
	psDashDotDot = 4
	psNull       = 5
	psUserStyle  = 7
	psAlternate  = 8
	psStyleMask  = 0x0000000F
	psEndcapMask = 0x00000F00
	psEndcapSq   = 0x00000100
	psEndcapFlat = 0x00000200
	psJoinMask   = 0x0000F000
	psJoinBevel  = 0x00001000
	psJoinMiter  = 0x00002000
	psGeometric  = 0x00010000
	defaultMiter = 10
)

// brush is a brush object ([MS-EMF] 2.2.12 LogBrush): a solid colour, a
// hatch, or a bitmap pattern.
type brush struct {
	style uint32
	color typeset.Color
	hatch uint32
	// pattern is the bitmap of a pattern brush, nil for another.
	pattern *typeset.ImageSource
	// mono is the bitmap of a brush of two colours, nil for another. Its
	// pattern is made when the brush paints ([player.monoPattern]).
	mono *monoPattern
}

// monoPattern is a one-bit bitmap a pattern brush was made of, which holds
// no colours of its own: its 0 bits paint in the text colour and its 1 bits
// in the background colour in force when the brush paints.
type monoPattern struct {
	bmi, bits []byte
	// text and bk are the colours the brush's pattern was made in.
	text, bk typeset.Color
}

// The brush styles ([MS-WMF] 2.1.1.4).
const (
	bsSolid        = 0
	bsNull         = 1
	bsHatched      = 2
	bsPattern      = 3
	bsDIBPattern   = 5
	bsDIBPatternPT = 6
)

// font is a font object ([MS-WMF] 2.2.1.2 Font, [MS-EMF] 2.2.13 LogFont).
type font struct {
	// height is the font's height in logical units: negative for the em
	// height, positive for the cell height (ascent plus descent), zero for
	// the default.
	height     float64
	width      float64
	escapement float64
	weight     int
	italic     bool
	underline  bool
	strikeout  bool
	charset    uint8
	face       string
	// widthChecked is set once [player.checkWidth] has compared width.
	widthChecked bool
}

// object is one entry of the object table: a pen, a brush, a font, or
// something else that takes a slot and draws nothing (a colour space). A
// region keeps its rectangles, a palette its entries as [palette] reads
// them.
type object struct {
	pen     *pen
	brush   *brush
	font    *font
	region  []box
	palette []byte
	used    bool
}

// The stock objects ([MS-EMF] 2.1.31), by their index with the high bit
// cleared.
var stockObjects = map[uint32]object{
	0:  {brush: &brush{style: bsSolid, color: typeset.Color{R: 1, G: 1, B: 1, A: 1}}, used: true},
	1:  {brush: &brush{style: bsSolid, color: gray(0xC0)}, used: true},
	2:  {brush: &brush{style: bsSolid, color: gray(0x80)}, used: true},
	3:  {brush: &brush{style: bsSolid, color: gray(0x40)}, used: true},
	4:  {brush: &brush{style: bsSolid, color: typeset.Black}, used: true},
	5:  {brush: &brush{style: bsNull}, used: true},
	6:  {pen: &pen{style: psSolid, color: typeset.Color{R: 1, G: 1, B: 1, A: 1}}, used: true},
	7:  {pen: &pen{style: psSolid, color: typeset.Black}, used: true},
	8:  {pen: &pen{style: psNull}, used: true},
	10: {font: &font{face: "Courier New"}, used: true},
	11: {font: &font{face: "Courier New"}, used: true},
	12: {font: &font{face: "Arial"}, used: true},
	13: {font: &font{face: "Arial", weight: 700}, used: true},
	14: {font: &font{face: "Arial"}, used: true},
	16: {font: &font{face: "Courier New"}, used: true},
	17: {font: &font{face: "Arial"}, used: true},
	18: {brush: &brush{style: bsSolid, color: typeset.Color{R: 1, G: 1, B: 1, A: 1}}, used: true},
	19: {pen: &pen{style: psSolid, color: typeset.Black}, used: true},
}

// gray returns the opaque grey of level v.
func gray(v float64) typeset.Color {
	return typeset.Color{R: v / 255, G: v / 255, B: v / 255, A: 1}
}

// clip is the clipping region of a device context, in device units: the
// intersection of a rectangle and a path, either absent. A rectangle
// intersects a rectangle exactly; a second path replaces the first, which
// keeps the picture's group nesting within what a layout accepts. The
// zero value clips nothing. A clip is never changed once a context holds
// it.
type clip struct {
	rect *box
	path *typeset.Path
}

// dc is a device context's drawing state ([MS-EMF] 3.1.1.1, [MS-WMF]
// 3.1.5): the values a SAVEDC record saves and a RESTOREDC brings back.
type dc struct {
	mapMode        int
	winOrg, winExt pt
	vpOrg, vpExt   pt
	world          typeset.Matrix

	pen   *pen
	brush *brush
	font  *font

	// palette is the selected palette's entries, nil for the default one.
	palette            []byte
	textColor, bkColor typeset.Color
	bkMode             int
	fillRule           typeset.FillRule
	textAlign          uint32
	charExtra          float64
	rop2               int
	arcDir             int
	graphicsMode       int
	miter              float64

	// cur is the current position, in logical units.
	cur pt
	// clip is nil when nothing clips.
	clip *clip
}

// newDC returns the default device context ([MS-EMF] 3.1.1.1 lists the
// defaults: MM_TEXT, a black pen, a white brush, black text on an opaque
// white background, the alternate fill mode).
func newDC() *dc {
	return &dc{
		mapMode:      mmText,
		winExt:       pt{X: 1, Y: 1},
		vpExt:        pt{X: 1, Y: 1},
		world:        typeset.Identity,
		pen:          stockObjects[7].pen,
		brush:        stockObjects[0].brush,
		font:         stockObjects[14].font,
		textColor:    typeset.Black,
		bkColor:      typeset.Color{R: 1, G: 1, B: 1, A: 1},
		bkMode:       bkOpaque,
		fillRule:     typeset.EvenOdd,
		rop2:         r2CopyPen,
		arcDir:       adCounterClockwise,
		graphicsMode: 1,
		miter:        defaultMiter,
	}
}
