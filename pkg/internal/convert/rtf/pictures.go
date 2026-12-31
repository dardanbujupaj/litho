package rtf

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"image/jpeg"
	"image/png"
	"io"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/rtf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// picture is a picture being read (RTF 1.9.1, Pictures): where its data
// lies in the source and how large it is drawn.
type picture struct {
	kind string
	// w and h are its size in its own units, goalW and goalH in twips.
	w, h, goalW, goalH int32
	scaleX, scaleY     int32
	crop               [4]int32
	// start and end are where its data lies, start -1 for none. broken is
	// set once something else than data came: the data starts again.
	start, end     int64
	binary, broken bool
	// border is the border around it, alike on its four sides.
	border border
	props  map[string]string
	// held is what the memory budget holds for props.
	held int64
}

// pictureKinds are the control words of a picture's format, the ones the
// reader draws true.
var pictureKinds = map[string]bool{
	"pngblip": true, "jpegblip": true, "emfblip": true, "wmetafile": true, "dibitmap": true, "macpict": false, "wbitmap": false, "pmmetafile": false,
}

// pictureCost is what a picture costs the memory budget: its record, its
// part of the package and its relationship.
const pictureCost = 640

func (r *reader) openPicture() {
	g := r.group()
	if g.dest == inSkip {
		return
	}
	p := &picture{scaleX: 100, scaleY: 100, start: -1}
	outer, shown := r.picture, g.dest == inBody
	r.picture = p
	g.dest = inPicture
	r.onClose(func() {
		r.picture = outer
		if rel := r.pictureRel(p); rel != "" && shown {
			r.pictures++
			r.addElem(r.inlinePicture(p, rel))
		} else if rel != "" && r.shape != nil {
			r.shape.picture = rel
		}
		r.mem.Release(p.held)
	})
}

func (r *reader) pictureWord(w string, v int) {
	p := r.picture
	p.broken = true
	n := clamp32(v)
	switch w {
	case "picw":
		p.w = n
	case "pich": //nolint:misspell // a control word
		p.h = n
	case "picwgoal", "picwGoal":
		p.goalW = max(n, 0)
	case "pichgoal", "pichGoal":
		p.goalH = max(n, 0)
	case "picscalex":
		p.scaleX = max(0, min(n, 10_000))
	case "picscaley":
		p.scaleY = max(0, min(n, 10_000))
	case "piccropt":
		p.crop[top] = n
	case "piccropl":
		p.crop[left] = n
	case "piccropb":
		p.crop[bottom] = n
	case "piccropr":
		p.crop[right] = n
	case "brdrw":
		p.border.width = clamp16(max(v, 0))
	case "brdrcf":
		p.border.color = n
	default:
		if _, ok := pictureKinds[w]; ok {
			p.kind = w
		}
		if b, ok := borderWords[w]; ok {
			p.border = border{style: b, width: borderWidth}
		}
	}
}

// pictureData records that the digits of the picture lie in b, at the
// offset at of the source: they start at the first one after the last control
// word or group that is followed by any (RTF 1.9.1, Pictures).
func (r *reader) pictureData(b []byte, at int64) {
	p := r.picture
	if p.binary {
		return
	}
	if p.start < 0 || p.broken {
		i := bytes.IndexAny(b, "0123456789abcdefABCDEF")
		if i < 0 {
			return
		}
		p.start, p.broken = at+int64(i), false
	}
	p.end = at + int64(len(b))
}

// pictureBinary records the data of a \bin.
func (r *reader) pictureBinary(start, end int64) {
	p := r.picture
	p.start, p.end, p.binary = start, end, true
}

// bytes returns a reader of the picture's data.
func (p *picture) bytes(src io.ReaderAt) io.Reader {
	if p.binary {
		return io.NewSectionReader(src, p.start, p.end-p.start)
	}
	return rtf.DataReader(src, p.start, p.end)
}

// pictureRel adds the picture's data as a part of the package and returns
// the relationship of the story's part to it, "" for a picture the reader
// does not draw.
func (r *reader) pictureRel(p *picture) string {
	if p.start < 0 || p.end <= p.start {
		return ""
	}
	if !pictureKinds[p.kind] && p.kind != "" {
		r.warn(warn.PictureFormatUnsupported, warn.Omitted, "a picture in the format "+warn.Shown(p.kind)+" is left out")
		return ""
	}
	if err := r.mem.Charge(pictureCost, "pictures"); err != nil {
		r.fail(err)
		return ""
	}
	src := r.src
	data := &picture{start: p.start, end: p.end, binary: p.binary}
	open := func() io.Reader { return data.bytes(src) }
	if p.kind == "dibitmap" {
		head := make([]byte, 40)
		// A bitmap that ends in its header does not decode, which the
		// conversion of the package warns of.
		if _, err := io.ReadFull(p.bytes(src), head); err == nil {
			file := bitmapHeader(head)
			open = func() io.Reader { return io.MultiReader(bytes.NewReader(file), data.bytes(src)) }
		}
	}
	r.parts++
	name := "word/media/picture" + strconv.Itoa(r.parts)
	r.pkg.AddPart(name, open)
	id := r.relate(r.story.part, ooxml.RelImage, name)
	if r.web {
		if r.media == nil {
			r.media = map[string]string{}
		}
		r.media[id] = name
	}
	return id
}

// bitmapHeader returns the header of the BMP file a device-independent
// bitmap of BITMAPINFOHEADER head makes ([MS-WMF], 2.2.2.3).
func bitmapHeader(head []byte) []byte {
	size := binary.LittleEndian.Uint32(head)
	depth := binary.LittleEndian.Uint16(head[14:])
	used := binary.LittleEndian.Uint32(head[32:])
	if used == 0 && depth <= 8 {
		used = 1 << depth
	}
	at := 14 + uint64(size) + 4*uint64(min(used, 1<<16))
	if binary.LittleEndian.Uint32(head[16:]) == 3 && size == 40 {
		at += 12 // the three masks
	}
	file := []byte{'B', 'M', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(file[10:], uint32(min(at, 1<<31))) //nolint:gosec // clamped on the line
	return file
}

// pixels returns the picture's own size, 0 for one that states none.
func (p *picture) pixels(src io.ReaderAt) (int32, int32) {
	decode := png.DecodeConfig
	switch p.kind {
	case "jpegblip":
		decode = jpeg.DecodeConfig
	case "pngblip":
	default:
		return 0, 0
	}
	c, err := decode(p.bytes(src))
	if err != nil && p.kind == "jpegblip" {
		c, err = png.DecodeConfig(p.bytes(src))
	}
	if err != nil {
		return 0, 0
	}
	return clamp32(c.Width), clamp32(c.Height)
}

// size returns the size the picture is drawn at, in twips.
func (p *picture) size(src io.ReaderAt) (int32, int32) {
	if p.goalW == 0 || p.goalH == 0 {
		if w, h := p.pixels(src); w > 0 && h > 0 {
			p.w, p.h = w, h
		}
	}
	side := func(goal, own, scale, crops int32) int32 {
		if goal == 0 {
			switch p.kind {
			case "wmetafile", "emfblip":
				// Hundredths of a millimeter.
				goal = int32(min(int64(own)*1440/2540, 1<<30)) //nolint:gosec // clamped on the line
			default:
				// Pixels, 96 an inch.
				goal = int32(min(int64(own)*15, 1<<30)) //nolint:gosec // clamped on the line
			}
		}
		return int32(max(0, min((int64(goal)-int64(crops))*int64(scale)/100, 1<<30))) //nolint:gosec // clamped on the line
	}
	return side(p.goalW, p.w, p.scaleX, p.crop[left]+p.crop[right]), side(p.goalH, p.h, p.scaleY, p.crop[top]+p.crop[bottom])
}

func relAttr(local, v string) xml.Attr {
	return xml.Attr{Name: xml.Name{Space: ooxml.NSR, Local: local}, Value: v}
}

// emu returns a length in twips in English Metric Units.
func emu(twips int32) string { return strconv.FormatInt(int64(twips)*635, 10) }

// inlinePicture returns the w:drawing that draws the picture of the
// relationship rel in its line.
func (r *reader) inlinePicture(p *picture, rel string) *ooxml.Element {
	w, h := p.size(r.src)
	id := strconv.Itoa(r.pictures)
	alt := p.props["wzDescription"]
	blip := r.ns(ooxml.NSA, "blip")
	blip.Attrs = []xml.Attr{relAttr("embed", rel)}
	fill := r.ns(ooxml.NSPic, "blipFill", blip)
	if p.crop != [4]int32{} && p.goalW > 0 && p.goalH > 0 {
		share := func(v, of int32) string { return strconv.FormatInt(int64(v)*100_000/int64(of), 10) }
		fill.Children = append(fill.Children, setAttrs(r.ns(ooxml.NSA, "srcRect"),
			"l", share(p.crop[left], p.goalW), "t", share(p.crop[top], p.goalH), "r", share(p.crop[right], p.goalW), "b", share(p.crop[bottom], p.goalH)))
	}
	fill.Children = append(fill.Children, r.ns(ooxml.NSA, "stretch", r.ns(ooxml.NSA, "fillRect")))
	var line, effect *ooxml.Element
	if b := p.border; b.style != 0 && b.style != borderNone {
		line, effect = r.pictureBorder(b)
	}
	xfrm := r.ns(ooxml.NSA, "xfrm", setAttrs(r.ns(ooxml.NSA, "off"), "x", "0", "y", "0"), setAttrs(r.ns(ooxml.NSA, "ext"), "cx", emu(w), "cy", emu(h)))
	if v := p.props["rotation"]; v != "" {
		xfrm.Attrs = append(xfrm.Attrs, attr("rot", strconv.FormatInt(propInt(v)*60_000/65_536, 10)))
	}
	s := &shape{props: p.props}
	if s.on("fFlipH", false) {
		xfrm.Attrs = append(xfrm.Attrs, attr("flipH", "1"))
	}
	if s.on("fFlipV", false) {
		xfrm.Attrs = append(xfrm.Attrs, attr("flipV", "1"))
	}
	if s.on("fLine", false) {
		line = setAttrs(r.ns(ooxml.NSA, "ln", r.ns(ooxml.NSA, "solidFill", setAttrs(r.ns(ooxml.NSA, "srgbClr"), "val", bgr(s.int("lineColor", 0))[1:]))),
			"w", strconv.FormatInt(s.int("lineWidth", 9525), 10))
	}
	frame := r.ns(ooxml.NSPic, "spPr", xfrm, setAttrs(r.ns(ooxml.NSA, "prstGeom"), "prst", "rect"))
	if line != nil {
		frame.Children = append(frame.Children, line)
	}
	pic := r.ns(ooxml.NSPic, "pic",
		r.ns(ooxml.NSPic, "nvPicPr", setAttrs(r.ns(ooxml.NSPic, "cNvPr"), "id", id, "name", ""), r.ns(ooxml.NSPic, "cNvPicPr")),
		fill,
		frame)
	inline := r.ns(ooxml.NSWP, "inline",
		setAttrs(r.ns(ooxml.NSWP, "extent"), "cx", emu(w), "cy", emu(h)),
		setAttrs(r.ns(ooxml.NSWP, "docPr"), "id", id, "name", "", "descr", alt),
		r.ns(ooxml.NSA, "graphic", setAttrs(r.ns(ooxml.NSA, "graphicData", pic), "uri", ooxml.NSPic)))
	if effect != nil {
		inline.Children = append(inline.Children, effect)
	}
	return r.el("drawing", inline)
}

// pictureBorder returns the line that draws the border b around a picture,
// outside it, and the room that takes in the picture's line.
//
// # Corpus evidence
//
//   - govdocs/rtf 247/247738.rtf: around a picture of 429.4 by 393.9 points,
//     Word prints a \box of \brdrw60 as 3 points on each side of it, in a
//     line of 399.9 points.
func (r *reader) pictureBorder(b border) (*ooxml.Element, *ooxml.Element) {
	width, compound := int32(b.width), "sng"
	switch borderStyles[b.style] {
	case "double":
		width, compound = 3*width, "dbl"
	case "triple":
		width, compound = 5*width, "tri"
	}
	line := setAttrs(r.ns(ooxml.NSA, "ln", r.ns(ooxml.NSA, "solidFill", setAttrs(r.ns(ooxml.NSA, "srgbClr"), "val", lineColor(r.color(b.color))))),
		"w", emu(width), "cmpd", compound)
	room := emu(width)
	return line, setAttrs(r.ns(ooxml.NSWP, "effectExtent"), "l", room, "t", room, "r", room, "b", room)
}

// lineColor returns the color v of a border, black for the automatic one.
func lineColor(v string) string {
	if v == "auto" {
		return "000000"
	}
	return v
}
