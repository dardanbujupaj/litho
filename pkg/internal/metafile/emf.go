package metafile

import (
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"strings"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/dib"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The EMF record types ([MS-EMF] 2.1.1) the reader acts on.
const (
	emrHeader                  = 1
	emrPolyBezier              = 2
	emrPolygon                 = 3
	emrPolyline                = 4
	emrPolyBezierTo            = 5
	emrPolyLineTo              = 6
	emrPolyPolyline            = 7
	emrPolyPolygon             = 8
	emrSetWindowExtEx          = 9
	emrSetWindowOrgEx          = 10
	emrSetViewportExtEx        = 11
	emrSetViewportOrgEx        = 12
	emrEOF                     = 14
	emrSetPixelV               = 15
	emrSetMapMode              = 17
	emrSetBkMode               = 18
	emrSetPolyFillMode         = 19
	emrSetROP2                 = 20
	emrSetTextAlign            = 22
	emrSetTextColor            = 24
	emrSetBkColor              = 25
	emrOffsetClipRgn           = 26
	emrMoveToEx                = 27
	emrSetMetaRgn              = 28
	emrExcludeClipRect         = 29
	emrIntersectClipRect       = 30
	emrScaleViewportExtEx      = 31
	emrScaleWindowExtEx        = 32
	emrSaveDC                  = 33
	emrRestoreDC               = 34
	emrSetWorldTransform       = 35
	emrModifyWorldTransform    = 36
	emrSelectObject            = 37
	emrCreatePen               = 38
	emrCreateBrushIndirect     = 39
	emrDeleteObject            = 40
	emrAngleArc                = 41
	emrEllipse                 = 42
	emrRectangle               = 43
	emrRoundRect               = 44
	emrArc                     = 45
	emrChord                   = 46
	emrPie                     = 47
	emrSelectPalette           = 48
	emrCreatePalette           = 49
	emrSetPaletteEntries       = 50
	emrResizePalette           = 51
	emrExtFloodFill            = 53
	emrLineTo                  = 54
	emrArcTo                   = 55
	emrPolyDraw                = 56
	emrSetArcDirection         = 57
	emrSetMiterLimit           = 58
	emrBeginPath               = 59
	emrEndPath                 = 60
	emrCloseFigure             = 61
	emrFillPath                = 62
	emrStrokeAndFillPath       = 63
	emrStrokePath              = 64
	emrWidenPath               = 66
	emrSelectClipPath          = 67
	emrAbortPath               = 68
	emrComment                 = 70
	emrFillRgn                 = 71
	emrFrameRgn                = 72
	emrInvertRgn               = 73
	emrPaintRgn                = 74
	emrExtSelectClipRgn        = 75
	emrBitBlt                  = 76
	emrStretchBlt              = 77
	emrMaskBlt                 = 78
	emrPlgBlt                  = 79
	emrSetDIBitsToDevice       = 80
	emrStretchDIBits           = 81
	emrExtCreateFontIndirectW  = 82
	emrExtTextOutA             = 83
	emrExtTextOutW             = 84
	emrPolyBezier16            = 85
	emrPolygon16               = 86
	emrPolyline16              = 87
	emrPolyBezierTo16          = 88
	emrPolylineTo16            = 89
	emrPolyPolyline16          = 90
	emrPolyPolygon16           = 91
	emrPolyDraw16              = 92
	emrCreateMonoBrush         = 93
	emrCreateDIBPatternBrushPT = 94
	emrExtCreatePen            = 95
	emrPolyTextOutA            = 96
	emrPolyTextOutW            = 97
	emrCreateColorSpace        = 99
	emrGLSRecord               = 102
	emrGLSBoundedRecord        = 103
	emrSmallTextOut            = 108
	emrAlphaBlend              = 114
	emrSetLayout               = 115
	emrTransparentBlt          = 116
	emrGradientFill            = 118
	emrSetTextJustification    = 120
	emrCreateColorSpaceW       = 122
)

// emfPlusSignature opens the comment records that carry EMF+ records
// ([MS-EMF] 2.3.3.4, EMR_COMMENT_EMFPLUS: "EMF+").
const emfPlusSignature = 0x2B464D45

// emfPlusHeader is the type of the EMF+ record that opens the first of
// those comments, whose low flag bit marks a dual file, its EMF records
// carrying the same picture ([MS-EMFPLUS] 2.3.3.3).
const emfPlusHeader = 0x4001

// objectHint bounds the object table preallocated from a header's handle
// count. Anti-DoS guard, not spec-mandated: a header states up to 65,535
// handles whatever its records fill. The table grows past it, up to
// [maxObjects], so no picture loses an object to it.
const objectHint = 1024

// emfHeader is what a picture's EMF header states ([MS-EMF] 2.3.4.2).
type emfHeader struct {
	bounds, frame box
	device, mm    pt
	handles       int
	title         string
}

// isEMF reports whether data opens with an EMF header record.
func isEMF(data []byte) bool {
	return len(data) >= 44 && binary.LittleEndian.Uint32(data) == emrHeader && string(data[40:44]) == " EMF"
}

// readEMFHeader reads the header record of data.
func readEMFHeader(data []byte) (emfHeader, error) {
	if !isEMF(data) {
		return emfHeader{}, fmt.Errorf("%w: no EMF header", ErrMalformed)
	}
	r := &rec{b: data}
	size := r.u32(4)
	if size < 88 || uint64(size) > uint64(len(data)) {
		return emfHeader{}, fmt.Errorf("%w: an EMF header of %d bytes", ErrMalformed, size)
	}
	h := emfHeader{
		bounds:  box{float64(r.i32(8)), float64(r.i32(12)), float64(r.i32(16)), float64(r.i32(20))},
		frame:   box{float64(r.i32(24)), float64(r.i32(28)), float64(r.i32(32)), float64(r.i32(36))},
		handles: int(r.u16(56)),
		device:  pt{X: float64(r.i32(72)), Y: float64(r.i32(76))},
		mm:      pt{X: float64(r.i32(80)), Y: float64(r.i32(84))},
	}
	if r.bad {
		return emfHeader{}, fmt.Errorf("%w: an EMF header that does not read", ErrMalformed)
	}
	h.title = emfTitle(data[:size], r.u32(60), r.u32(64))
	return h, nil
}

// emfTitle returns the picture's title of the header record hdr, whose
// description is n UTF-16 units at off ([MS-EMF] 2.3.4.2,
// EmfDescriptionBuffer): the program's name, a null, the picture's name
// and two nulls, as GDI's CreateEnhMetaFile takes it. "" for a description
// of the program alone, or one that does not read.
func emfTitle(hdr []byte, n, off uint32) string {
	r := &rec{b: hdr}
	raw := r.span(off, min(n, uint32(len(hdr)))*2) //nolint:gosec // hdr is as long as a 32-bit size field states
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	_, title, _ := strings.Cut(string(utf16.Decode(units)), "\x00")
	title, _, _ = strings.Cut(title, "\x00")
	return strings.Join(strings.Fields(title), " ")
}

// playEMF plays the records of the EMF data and returns the frame of the
// picture in device units and its natural size in points.
func (p *player) playEMF(data []byte) (frame box, w, h float64, err error) {
	hd, err := readEMFHeader(data)
	if err != nil {
		return box{}, 0, 0, err
	}
	if hd.device.X > 0 && hd.device.Y > 0 && hd.mm.X > 0 && hd.mm.Y > 0 {
		p.pxPerMM = pt{X: hd.device.X / hd.mm.X, Y: hd.device.Y / hd.mm.Y}
	}
	// The frame is in hundredths of a millimetre ([MS-EMF] 2.2.9); the
	// bounds, in device units, stand in for a frame of no area.
	fr := hd.frame.norm()
	frame = box{
		float64(fr.x0 / 100 * p.pxPerMM.X), float64(fr.y0 / 100 * p.pxPerMM.Y),
		float64(fr.x1 / 100 * p.pxPerMM.X), float64(fr.y1 / 100 * p.pxPerMM.Y),
	}
	if !(frame.w() > 0) || !(frame.h() > 0) {
		b := hd.bounds.norm()
		frame = box{b.x0, b.y0, b.x1 + 1, b.y1 + 1}
	}
	w = frame.w() / p.pxPerMM.X * 72 / 25.4
	h = frame.h() / p.pxPerMM.Y * 72 / 25.4
	p.title = hd.title
	p.reach = reachOf(frame)
	p.device, p.mm = hd.device, hd.mm
	p.objs = make([]object, 0, min(hd.handles, objectHint))

	off, n := 0, 0
	plus, plusOnly, dual := false, true, true
	for off+8 <= len(data) && !p.done {
		if n%100 == 0 && p.ctx.Err() != nil {
			return box{}, 0, 0, p.ctx.Err()
		}
		n++
		typ := binary.LittleEndian.Uint32(data[off:])
		size := binary.LittleEndian.Uint32(data[off+4:])
		if size < 8 || size%4 != 0 || uint64(size) > uint64(len(data)-off) {
			p.malformed(fmt.Sprintf("EMF record %d of %d bytes", typ, size))
			break
		}
		r := &rec{b: data[off : off+int(size)]} // fits int: at most len(data)-off, checked above
		off += int(size)                        // fits int: as above
		if typ == emrEOF {
			break
		}
		if typ == emrComment && r.u32(12) == emfPlusSignature {
			plus = true
			if r.u16(16) == emfPlusHeader {
				dual = r.u16(18)&1 != 0
			}
			continue
		}
		if typ != emrHeader && typ != emrComment && drawsSomething(typ) {
			plusOnly = false
		}
		p.emfRecord(typ, r)
		if r.bad && !p.done {
			p.malformed(fmt.Sprintf("EMF record %d", typ))
		}
	}
	switch {
	case plus && plusOnly:
		p.warn(warn.PictureFormatUnsupported, warn.Omitted, "an EMF+ picture without EMF records is not drawn")
	case plus && !dual:
		p.warn(warn.PictureFormatUnsupported, warn.Omitted, "the EMF+ records of a picture whose EMF records do not repeat them are not drawn")
	}
	p.flushStroke()
	return frame, w, h, nil
}

// drawsSomething reports whether an EMF record type paints: the drawing,
// text and bitmap records.
func drawsSomething(t uint32) bool {
	switch t {
	case emrPolyBezier, emrPolygon, emrPolyline, emrPolyBezierTo, emrPolyLineTo, emrPolyPolyline, emrPolyPolygon,
		emrSetPixelV, emrAngleArc, emrEllipse, emrRectangle, emrRoundRect, emrArc, emrChord, emrPie, emrLineTo, emrArcTo,
		emrPolyDraw, emrFillPath, emrStrokeAndFillPath, emrStrokePath, emrFillRgn, emrFrameRgn, emrPaintRgn,
		emrBitBlt, emrStretchBlt, emrMaskBlt, emrPlgBlt, emrSetDIBitsToDevice, emrStretchDIBits, emrExtTextOutA,
		emrExtTextOutW, emrPolyBezier16, emrPolygon16, emrPolyline16, emrPolyBezierTo16, emrPolylineTo16,
		emrPolyPolyline16, emrPolyPolygon16, emrPolyDraw16, emrPolyTextOutA, emrPolyTextOutW, emrSmallTextOut,
		emrAlphaBlend, emrTransparentBlt, emrGradientFill,
		emrInvertRgn, emrExtFloodFill, emrGLSRecord, emrGLSBoundedRecord:
		return true
	}
	return false
}

// points reads count points from off, 32-bit pairs or, when small is
// set, 16-bit pairs ([MS-EMF] 2.2.21 PointL, 2.2.22 PointS).
func points(r *rec, off int, count uint32, small bool) []pt {
	sz := uint32(8)
	if small {
		sz = 4
	}
	if uint64(count)*uint64(sz) > uint64(len(r.b)) {
		r.bad = true
		return nil
	}
	n := int(count) // fits int: at most len(r.b)/4, checked above
	out := make([]pt, n)
	for i := range n {
		if small {
			out[i] = pt{X: float64(r.i16(off + 4*i)), Y: float64(r.i16(off + 4*i + 2))}
		} else {
			out[i] = pt{X: float64(r.i32(off + 8*i)), Y: float64(r.i32(off + 8*i + 4))}
		}
	}
	return out
}

// polyPoints reads the polygons of a POLYPOLYGON or POLYPOLYLINE record
// ([MS-EMF] 2.3.5.28): their count, the total of their points, the count of
// each, then the points.
func polyPoints(r *rec, small bool) [][]pt {
	np, total := r.u32(24), r.u32(28)
	if uint64(np)*4 > uint64(len(r.b)) {
		r.bad = true
		return nil
	}
	n := int(np) // fits int: at most len(r.b)/4, checked above
	all := points(r, 32+4*n, total, small)
	if r.bad {
		return nil
	}
	polys := make([][]pt, 0, n)
	at := uint64(0)
	for i := range n {
		c := uint64(r.u32(32 + 4*i))
		if at+c > uint64(len(all)) {
			r.bad = true
			return nil
		}
		polys = append(polys, all[at:at+c])
		at += c
	}
	return polys
}

// rectL reads a RectL at off ([MS-EMF] 2.2.21).
func rectL(r *rec, off int) box {
	return box{float64(r.i32(off)), float64(r.i32(off + 4)), float64(r.i32(off + 8)), float64(r.i32(off + 12))}
}

// pointL reads a PointL at off.
func pointL(r *rec, off int) pt {
	return pt{X: float64(r.i32(off)), Y: float64(r.i32(off + 4))}
}

// xform reads an XForm at off ([MS-EMF] 2.2.28).
func xform(r *rec, off int) typeset.Matrix {
	return typeset.Matrix{A: r.f32(off), B: r.f32(off + 4), C: r.f32(off + 8), D: r.f32(off + 12), E: r.f32(off + 16), F: r.f32(off + 20)}
}

// regionRects reads the rectangles of a RegionData object ([MS-EMF]
// 2.2.24) of n bytes at off.
func regionRects(r *rec, off int, n uint32) []box {
	if n < 32 {
		return nil
	}
	data := r.span(uint32(off), n) //nolint:gosec // off is a fixed field offset
	if data == nil {
		return nil
	}
	h := &rec{b: data}
	count := h.u32(8)
	if uint64(count)*16 > uint64(n)-32 {
		r.bad = true
		return nil
	}
	out := make([]box, 0, count)
	for i := range int(count) { // fits int: at most len(data)/16, checked above
		out = append(out, rectL(h, 32+16*i))
	}
	return out
}

// emfRecord plays one EMF record.
func (p *player) emfRecord(typ uint32, r *rec) {
	if typ != emrLineTo && typ != emrMoveToEx {
		p.flushStroke()
	}
	d := p.dc
	switch typ {
	case emrHeader, emrComment:
	case emrPolyBezier, emrPolyBezier16:
		pts := points(r, 28, r.u32(24), typ == emrPolyBezier16)
		if !r.bad {
			p.bezier(pts, false)
		}
	case emrPolygon, emrPolygon16:
		pts := points(r, 28, r.u32(24), typ == emrPolygon16)
		if !r.bad {
			p.polyline(pts, true)
		}
	case emrPolyline, emrPolyline16:
		pts := points(r, 28, r.u32(24), typ == emrPolyline16)
		if !r.bad {
			p.polyline(pts, false)
		}
	case emrPolyBezierTo, emrPolyBezierTo16:
		pts := points(r, 28, r.u32(24), typ == emrPolyBezierTo16)
		if !r.bad {
			p.bezier(pts, true)
		}
	case emrPolyLineTo, emrPolylineTo16:
		pts := points(r, 28, r.u32(24), typ == emrPolylineTo16)
		if !r.bad {
			p.polyTo(pts)
		}
	case emrPolyPolyline, emrPolyPolyline16:
		polys := polyPoints(r, typ == emrPolyPolyline16)
		if !r.bad {
			p.polyPolygon(polys, false)
		}
	case emrPolyPolygon, emrPolyPolygon16:
		polys := polyPoints(r, typ == emrPolyPolygon16)
		if !r.bad {
			p.polyPolygon(polys, true)
		}
	case emrPolyDraw, emrPolyDraw16:
		count := r.u32(24)
		small := typ == emrPolyDraw16
		pts := points(r, 28, count, small)
		sz := 8
		if small {
			sz = 4
		}
		types := r.bytes(28+sz*len(pts), len(pts))
		if !r.bad {
			p.polyDraw(pts, types)
		}
	case emrSetWindowExtEx, emrSetViewportExtEx:
		v := pt{X: float64(r.i32(8)), Y: float64(r.i32(12))}
		if r.bad || v.X == 0 || v.Y == 0 {
			return
		}
		if typ == emrSetWindowExtEx {
			d.winExt = v
		} else {
			d.vpExt = v
		}
	case emrSetWindowOrgEx:
		d.winOrg = pointL(r, 8)
	case emrSetViewportOrgEx:
		d.vpOrg = pointL(r, 8)
	case emrScaleViewportExtEx, emrScaleWindowExtEx:
		xn, xd, yn, yd := float64(r.i32(8)), float64(r.i32(12)), float64(r.i32(16)), float64(r.i32(20))
		if xd == 0 || yd == 0 || xn == 0 || yn == 0 {
			return
		}
		if typ == emrScaleWindowExtEx {
			d.winExt = pt{X: float64(d.winExt.X*xn) / xd, Y: float64(d.winExt.Y*yn) / yd}
		} else {
			d.vpExt = pt{X: float64(d.vpExt.X*xn) / xd, Y: float64(d.vpExt.Y*yn) / yd}
		}
	case emrSetPixelV:
		q, c := pointL(r, 8), r.u32(16)
		if !p.charge(pixelPoints) {
			return
		}
		m := p.matrix()
		a := apply(m, q)
		p.paint(&typeset.Path{Ops: rectOps(box{a.X, a.Y, a.X + 1, a.Y + 1}), Fill: &typeset.Fill{Color: p.color(c)}})
	case emrSetMapMode:
		if v := r.u32(8); v >= mmText && v <= mmAnisotropic {
			if v == mmIsotropic && d.mapMode != mmIsotropic && p.device.X > 0 && p.device.Y > 0 && p.mm.X > 0 && p.mm.Y > 0 {
				// The mode starts from tenths of a millimetre, y up, until
				// the records set its extents: a window alone maps onto the
				// whole device.
				d.winExt = pt{X: p.mm.X * 10, Y: p.mm.Y * 10}
				d.vpExt = pt{X: p.device.X, Y: -p.device.Y}
			}
			d.mapMode = int(v) // fits int: at most mmAnisotropic, checked above
		}
	case emrSetBkMode:
		d.bkMode = int(r.u32(8) & 3) // fits int: two bits
	case emrSetPolyFillMode:
		if r.u32(8) == 2 {
			d.fillRule = typeset.NonZero
		} else {
			d.fillRule = typeset.EvenOdd
		}
	case emrSetROP2:
		d.rop2 = int(r.u32(8) & 0xFF) // fits int: one byte
	case emrSetTextAlign:
		d.textAlign = r.u32(8)
	case emrSetTextColor:
		d.textColor = p.color(r.u32(8))
	case emrSetBkColor:
		d.bkColor = p.color(r.u32(8))
	case emrMoveToEx:
		p.moveTo(pointL(r, 8))
	case emrLineTo:
		p.lineTo(pointL(r, 8))
	case emrIntersectClipRect, emrExcludeClipRect:
		b := rectL(r, 8)
		if r.bad {
			return
		}
		m := p.matrix()
		a, c := apply(m, pt{X: b.x0, Y: b.y0}), apply(m, pt{X: b.x1, Y: b.y1})
		p.intersectClip([]box{{a.X, a.Y, c.X, c.Y}}, typ == emrExcludeClipRect)
	case emrExtSelectClipRgn:
		n, mode := r.u32(8), r.u32(12)
		rects := regionRects(r, 16, n)
		if !r.bad {
			p.setClip(rects, mode)
		}
	case emrSaveDC:
		p.save()
	case emrRestoreDC:
		p.restore(int(r.i32(8)))
	case emrSetWorldTransform:
		if m := xform(r, 8); !r.bad && finiteMatrix(m) {
			d.world = m
		}
	case emrModifyWorldTransform:
		m, mode := xform(r, 8), r.u32(32)
		if r.bad {
			return
		}
		switch mode {
		case 1:
			d.world = typeset.Identity
		case 2:
			d.world = then(m, d.world)
		case 3:
			d.world = then(d.world, m)
		case 4:
			d.world = m
		}
	case emrSelectObject:
		p.selectObject(r.u32(8))
	case emrDeleteObject:
		p.deleteObject(r.u32(8))
	case emrCreatePen:
		i := r.u32(8)
		pn := &pen{style: r.u32(12), width: math.Abs(float64(r.i32(16))), color: p.color(r.u32(24))}
		if !r.bad {
			p.put(i, object{pen: pn})
		}
	case emrExtCreatePen:
		p.extCreatePen(r)
	case emrCreateBrushIndirect:
		i := r.u32(8)
		b := &brush{style: r.u32(12), color: p.color(r.u32(16)), hatch: r.u32(20)}
		if !r.bad {
			p.put(i, object{brush: b})
		}
	case emrCreateMonoBrush, emrCreateDIBPatternBrushPT:
		i, usage := r.u32(8), r.u32(12)
		bmi, bits := r.span(r.u32(16), r.u32(20)), r.span(r.u32(24), r.u32(28))
		if r.bad {
			return
		}
		if b, ok := p.patternBrush(bmi, bits, usage, typ == emrCreateMonoBrush); ok {
			p.put(i, object{brush: b})
		}
	case emrCreatePalette:
		i, pal := r.u32(8), palette(r, 14)
		if !r.bad {
			p.put(i, object{palette: pal})
		}
	case emrSelectPalette:
		if i := r.u32(8); i&0x80000000 != 0 {
			d.palette = nil
		} else {
			p.selectObject(i)
		}
	case emrSetPaletteEntries, emrResizePalette:
		p.ignored("palette change")
	case emrCreateColorSpace, emrCreateColorSpaceW:
		p.put(r.u32(8), object{})
	case emrExtCreateFontIndirectW:
		p.put(r.u32(8), object{font: logFontW(r, 12)})
	case emrAngleArc:
		c, rad, start, sweep := pointL(r, 8), float64(r.u32(16)), r.f32(20), r.f32(24)
		if !r.bad {
			p.angleArc(c, rad, start, sweep)
		}
	case emrEllipse:
		if b := rectL(r, 8); !r.bad {
			p.ellipse(b)
		}
	case emrRectangle:
		if b := rectL(r, 8); !r.bad {
			p.rectangle(b)
		}
	case emrRoundRect:
		b, c := rectL(r, 8), pointL(r, 24)
		if !r.bad {
			p.roundRect(b, c.X, c.Y)
		}
	case emrArc, emrChord, emrPie, emrArcTo:
		b, s, e := rectL(r, 8), pointL(r, 24), pointL(r, 32)
		if r.bad {
			return
		}
		kind := map[uint32]int{emrArc: arcOpen, emrChord: arcChord, emrPie: arcPie, emrArcTo: arcTo}[typ]
		p.arc(b, s, e, kind)
	case emrSetArcDirection:
		d.arcDir = int(r.u32(8) & 3) // fits int: two bits
	case emrSetMiterLimit:
		d.miter = float64(r.u32(8))
	case emrBeginPath:
		p.path, p.inPath, p.open = nil, true, false
	case emrEndPath:
		p.inPath = false
	case emrAbortPath:
		p.path, p.inPath, p.open = nil, false, false
	case emrCloseFigure:
		if p.inPath && p.open {
			p.path = append(p.path, typeset.PathOp{Kind: typeset.ClosePath})
			p.open = false
		}
	case emrFillPath, emrStrokeAndFillPath, emrStrokePath:
		p.paintPath(typ != emrStrokePath, typ != emrFillPath)
	case emrSelectClipPath:
		ops := p.path
		p.path, p.inPath, p.open = nil, false, false
		p.clipPath(ops, d.fillRule, r.u32(8))
	case emrFillRgn, emrPaintRgn, emrFrameRgn:
		p.fillRegion(typ, r)
	case emrBitBlt, emrStretchBlt, emrStretchDIBits, emrSetDIBitsToDevice, emrAlphaBlend, emrTransparentBlt:
		p.emfBitmap(typ, r)
	case emrMaskBlt, emrPlgBlt:
		p.unsupported("MASKBLT and PLGBLT")
	case emrExtTextOutW, emrExtTextOutA:
		p.extTextOut(r, typ == emrExtTextOutW)
	case emrSmallTextOut:
		p.smallTextOut(r)
	case emrPolyTextOutA, emrPolyTextOutW:
		p.unsupported("POLYTEXTOUT")
	case emrGradientFill:
		p.gradientFill(r)
	case emrInvertRgn, emrExtFloodFill:
		p.unsupported("region inversion and flood fill")
	case emrGLSRecord, emrGLSBoundedRecord:
		p.unsupported("OpenGL")
	case emrOffsetClipRgn:
		if d.clip != nil {
			p.ignored("clip offset")
		}
	case emrSetMetaRgn:
		if d.clip != nil {
			p.ignored("meta-region")
		}
	case emrWidenPath:
		p.ignored("path widening")
	case emrSetLayout:
		if r.u32(8) != 0 {
			p.ignored("mirrored layout")
		}
	case emrSetTextJustification:
		if r.i32(8) != 0 {
			p.ignored("text justification")
		}
	}
	if r.bad && (typ == emrExtTextOutW || typ == emrExtTextOutA || typ == emrSmallTextOut) {
		// A string whose bytes are not there changes nothing the records
		// after it read.
		p.skipped("EMF text")
		r.bad = false
	}
}

// ends reports whether err ends the picture, and the conversion with it: the
// context's end or a limit does.
func (p *player) ends(err error) bool {
	if p.ctx.Err() == nil && !limits.Stops(err) {
		return false
	}
	p.done, p.fatal = true, err
	return true
}

// stop reports whether err ends the picture ([player.ends]); a bitmap that
// does not decode is reported and skipped.
func (p *player) stop(err error) bool {
	if p.ends(err) {
		return true
	}
	p.warn(warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a bitmap is left out: %v", err))
	return false
}

// palette returns the entries of a LogPalette whose count of entries is at
// off ([MS-EMF] 2.2.17, [MS-WMF] 2.2.1.3): four bytes each, red, green, blue
// and a flag, where the record holds them.
func palette(r *rec, off int) []byte { return r.bytes(off+2, 4*int(r.u16(off))) }

// logFontW reads a LogFontW at off ([MS-EMF] 2.2.13).
func logFontW(r *rec, off int) *font {
	f := &font{
		height:     float64(r.i32(off)),
		width:      float64(r.i32(off + 4)),
		escapement: float64(r.i32(off + 8)),
		weight:     int(r.i32(off + 16)),
		italic:     r.u8(off+20) != 0,
		underline:  r.u8(off+21) != 0,
		strikeout:  r.u8(off+22) != 0,
		charset:    r.u8(off + 23),
	}
	var name []uint16
	for i := range 32 {
		c := r.u16(off + 28 + 2*i)
		if c == 0 {
			break
		}
		name = append(name, c)
	}
	f.face = string(utf16Run(name, nil).runes)
	// A font record cut short keeps the fields it holds, the rest zero.
	r.bad = false
	if f.weight < 0 || f.weight > 1000 {
		f.weight = 400
	}
	return f
}

// maxDashEntries is the most lengths the style array of a pen holds: GDI's
// ExtCreatePen makes no pen of more.
const maxDashEntries = 16

// extCreatePen reads an EMR_EXTCREATEPEN record ([MS-EMF] 2.3.7.9).
func (p *player) extCreatePen(r *rec) {
	i := r.u32(8)
	style, width, bstyle, col := r.u32(28), r.u32(32), r.u32(36), r.u32(40)
	nEntries := r.u32(48)
	if r.bad {
		return
	}
	pn := &pen{style: style, width: float64(width), color: p.color(col)}
	switch bstyle {
	case bsSolid:
	case bsNull:
		pn.style = pn.style&^psStyleMask | psNull
	case bsHatched:
		pn.hatch = new(r.u32(44))
	default:
		p.approximated("a pen of a bitmap pattern is drawn in one colour")
	}
	switch {
	case style&psStyleMask != psUserStyle:
	case nEntries > maxDashEntries:
		p.approximated(fmt.Sprintf("a pen of more than %d dashes and gaps is drawn solid", maxDashEntries))
	default:
		for k := range int(nEntries) { // fits int: at most maxDashEntries
			pn.dash = append(pn.dash, float64(r.u32(52+4*k)))
		}
		if r.bad {
			// A dash array cut short leaves the pen solid.
			r.bad = false
			pn.dash = nil
		}
	}
	p.put(i, object{pen: pn})
}

// paintPath fills, strokes or both the path a BEGINPATH bracket built, and
// discards it ([MS-EMF] 2.3.5.9, 2.3.5.38, 2.3.5.39).
func (p *player) paintPath(fill, stroke bool) {
	ops := p.path
	p.path, p.inPath, p.open = nil, false, false
	if len(ops) == 0 {
		return
	}
	var f *typeset.Fill
	var s *typeset.Stroke
	if fill {
		f = p.fill()
	}
	if stroke {
		s = p.stroke(p.matrix())
	}
	p.shape(ops, f, s)
}

// fillRegion paints a region record ([MS-EMF] 2.3.5.10 FILLRGN, 2.3.5.11
// FRAMERGN, 2.3.5.31 PAINTRGN): its rectangles, in logical units, filled
// with the record's brush or the selected one; a frame is drawn as the
// rectangles' outlines in the brush's colour.
func (p *player) fillRegion(typ uint32, r *rec) {
	var rects []box
	var b *brush
	switch typ {
	case emrPaintRgn:
		rects = regionRects(r, 28, r.u32(24))
		b = p.dc.brush
	default:
		n, ih := r.u32(24), r.u32(28)
		off := 32
		if typ == emrFrameRgn {
			off = 40
		}
		rects = regionRects(r, off, n)
		if ih&0x80000000 != 0 {
			b = stockObjects[ih&^0x80000000].brush
		} else if o := p.object(ih); o != nil {
			b = o.brush
		}
	}
	if r.bad || len(rects) == 0 || b == nil {
		return
	}
	saved := p.dc.brush
	p.dc.brush = b
	var ops []typeset.PathOp
	for i, rc := range rects {
		if p.canceled(i) {
			break
		}
		ops = append(ops, p.boxPath(rc)...)
	}
	if typ == emrFrameRgn {
		if b.style != bsNull {
			p.approximated("the frame of a region is drawn as a thin line")
			p.paint(&typeset.Path{Ops: ops, Stroke: &typeset.Stroke{Color: b.color, Width: 1}})
		}
	} else if f := p.fill(); f != nil {
		// The fill is shared with the shapes drawn before it.
		region := *f
		region.Rule = typeset.NonZero
		p.checkROP2()
		p.paint(&typeset.Path{Ops: ops, Fill: &region})
	}
	p.dc.brush = saved
}

// The ternary raster operations of [MS-WMF] 2.1.1.31 a bitmap or pattern
// record draws.
const (
	ropBlackness  = 0x00000042
	ropNotSrcCopy = 0x00330008
	ropSrcInvert  = 0x00660046
	ropSrcAnd     = 0x008800C6
	ropNop        = 0x00AA0029
	ropSrcCopy    = 0x00CC0020
	ropSrcPaint   = 0x00EE0086
	ropPatCopy    = 0x00F00021
	ropPatInvert  = 0x005A0049
	ropDstInvert  = 0x00550009
	ropWhiteness  = 0x00FF0062
)

// emfBitmap plays a bitmap record ([MS-EMF] 2.3.1).
func (p *player) emfBitmap(typ uint32, r *rec) {
	var dst box
	var src image.Rectangle
	var rop, usage uint32
	var bmi, bits []byte
	var key *uint32
	alpha, opacity := false, 1.0
	switch typ {
	case emrBitBlt, emrStretchBlt, emrAlphaBlend, emrTransparentBlt:
		x, y, cx, cy := r.i32(24), r.i32(28), r.i32(32), r.i32(36)
		rop = r.u32(40)
		sx, sy := r.i32(44), r.i32(48)
		usage = r.u32(80)
		bmi, bits = r.span(r.u32(84), r.u32(88)), r.span(r.u32(92), r.u32(96))
		scx, scy := cx, cy
		if typ != emrBitBlt {
			scx, scy = r.i32(100), r.i32(104)
		}
		dst = box{float64(x), float64(y), float64(x) + float64(cx), float64(y) + float64(cy)}
		src = image.Rect(int(sx), int(sy), intconv.Clamp(int64(sx)+int64(scx)), intconv.Clamp(int64(sy)+int64(scy)))
		switch typ {
		case emrAlphaBlend:
			// The BLENDFUNCTION sits where the raster operation does: its
			// constant alpha in the third byte, AC_SRC_ALPHA in the fourth
			// when the bitmap carries its own ([MS-EMF] 2.3.1.1).
			alpha = rop>>24&1 != 0
			opacity = float64(rop>>16&0xFF) / 255
			rop = ropSrcCopy
		case emrTransparentBlt:
			// The colour where the raster operation sits draws nothing
			// ([MS-EMF] 2.3.1.8).
			k := rop & 0xFFFFFF
			key = &k
			rop = ropSrcCopy
		}
	case emrStretchDIBits:
		x, y := r.i32(24), r.i32(28)
		sx, sy, scx, scy := r.i32(32), r.i32(36), r.i32(40), r.i32(44)
		bmi, bits = r.span(r.u32(48), r.u32(52)), r.span(r.u32(56), r.u32(60))
		usage, rop = r.u32(64), r.u32(68)
		cx, cy := r.i32(72), r.i32(76)
		dst = box{float64(x), float64(y), float64(x) + float64(cx), float64(y) + float64(cy)}
		src = image.Rect(int(sx), int(sy), intconv.Clamp(int64(sx)+int64(scx)), intconv.Clamp(int64(sy)+int64(scy)))
	case emrSetDIBitsToDevice:
		x, y := r.i32(24), r.i32(28)
		sx, sy, scx, scy := r.i32(32), r.i32(36), r.i32(40), r.i32(44)
		bmi, bits = r.span(r.u32(48), r.u32(52)), r.span(r.u32(56), r.u32(60))
		usage, rop = r.u32(64), ropSrcCopy
		dst = box{float64(x), float64(y), float64(x) + float64(scx), float64(y) + float64(scy)}
		src = image.Rect(int(sx), int(sy), intconv.Clamp(int64(sx)+int64(scx)), intconv.Clamp(int64(sy)+int64(scy)))
	}
	if r.bad || opacity == 0 {
		return
	}
	p.blit(blitArgs{dst: dst, src: src, rop: rop, bmi: bmi, bits: bits, usage: usage, alpha: alpha, opacity: opacity, key: key, bottomUp: typ == emrStretchDIBits || typ == emrSetDIBitsToDevice})
}

// blitArgs are what a bitmap record draws: a bitmap, or a pattern when
// bmi is empty, into the logical rectangle dst under the raster operation
// rop. src is the part of the bitmap drawn; bottomUp marks a source
// rectangle measured from the bitmap's bottom row, as the
// device-independent records measure it. alpha marks 32-bit pixels whose
// fourth byte is a premultiplied alpha, opacity a constant alpha, and key
// a colour that draws nothing.
type blitArgs struct {
	dst       box
	src       image.Rectangle
	rop       uint32
	bmi, bits []byte
	usage     uint32
	alpha     bool
	opacity   float64
	key       *uint32
	bottomUp  bool
}

// blit plays a bitmap record's drawing.
func (p *player) blit(a blitArgs) {
	dst, src, rop, bmi, bits, usage := a.dst, a.src, a.rop, a.bmi, a.bits, a.usage
	if dst.w() == 0 || dst.h() == 0 || rop == ropNop {
		return
	}
	switch rop {
	case ropBlackness, ropWhiteness:
		c := typeset.Black
		if rop == ropWhiteness {
			c = typeset.Color{R: 1, G: 1, B: 1, A: 1}
		}
		p.paint(&typeset.Path{Ops: p.boxPath(dst.norm()), Fill: &typeset.Fill{Color: c}})
		return
	case ropDstInvert:
		p.blend(&typeset.Path{Ops: p.boxPath(dst.norm()), Fill: &typeset.Fill{Color: typeset.Color{R: 1, G: 1, B: 1, A: 1}}}, typeset.BlendDifference)
		return
	}
	if len(bmi) == 0 {
		switch rop {
		case ropPatCopy:
			if f := p.fill(); f != nil {
				p.paint(&typeset.Path{Ops: p.boxPath(dst.norm()), Fill: f})
			}
		case ropPatInvert:
			if f := p.fill(); f != nil {
				p.blend(&typeset.Path{Ops: p.boxPath(dst.norm()), Fill: f}, typeset.BlendDifference)
			}
		default:
			p.warn(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a fill under the raster operation 0x%08X is not drawn", rop))
		}
		return
	}
	var sr *image.Rectangle
	if !src.Empty() {
		sr = &src
		if a.bottomUp {
			if d, err := dib.Parse(bmi, bits, usage); err == nil && !d.TopDown {
				s := image.Rect(src.Min.X, intconv.Clamp(int64(d.Height)-int64(src.Max.Y)), src.Max.X, intconv.Clamp(int64(d.Height)-int64(src.Min.Y)))
				sr = &s
			}
		}
	}
	img, err := p.bitmap(bmi, bits, usage, sr, pixelOps{invert: rop == ropNotSrcCopy, alpha: a.alpha, key: a.key})
	if err != nil {
		p.stop(err)
		return
	}
	if img == nil {
		return
	}
	m := p.matrix()
	n := dst
	// A negative extent mirrors the bitmap ([MS-EMF] 2.3.1.6): the image's
	// unit square maps to dst corner to corner.
	g := typeset.Matrix{A: n.w(), D: n.h(), E: n.x0, F: n.y0}
	g = then(g, m)
	if !finiteMatrix(g) {
		return
	}
	for _, q := range [4]pt{{}, {X: 1}, {Y: 1}, {X: 1, Y: 1}} {
		p.extend(apply(g, q))
	}
	var frag typeset.Fragment
	if g.B == 0 && g.C == 0 && g.A > 0 && g.D > 0 {
		frag = &typeset.Image{Rect: typeset.Rect{X: g.E, Y: g.F, Width: g.A, Height: g.D}, Source: img}
	} else {
		frag = &typeset.Group{Transform: g, Content: []typeset.Fragment{&typeset.Image{Rect: typeset.Rect{Width: 1, Height: 1}, Source: img}}}
	}
	if a.opacity > 0 && a.opacity < 1 {
		frag = &typeset.Group{Transform: typeset.Identity, Opacity: a.opacity, Content: []typeset.Fragment{frag}}
	}
	switch rop {
	case ropSrcAnd:
		p.blend(frag, typeset.BlendMultiply)
	case ropSrcPaint:
		p.blend(frag, typeset.BlendLighten)
	case ropSrcInvert:
		p.blend(frag, typeset.BlendDifference)
	default:
		if rop != ropSrcCopy && rop != ropNotSrcCopy {
			p.approximated(fmt.Sprintf("a bitmap under the raster operation 0x%08X is drawn over what lies beneath it", rop))
		}
		p.flushStroke()
		p.emit(frag)
	}
}

// blend adds f under a blend mode: the raster operations that combine a
// bitmap with what lies beneath it, AND, OR and XOR, are the multiply,
// lighten and difference blends for black and white and close to them
// for colours. A metafile is played on white paper.
func (p *player) blend(f typeset.Fragment, mode typeset.BlendMode) {
	p.flushStroke()
	p.emit(&typeset.Group{Transform: typeset.Identity, Blend: mode, OnPaper: mode != typeset.BlendMultiply, Content: []typeset.Fragment{f}})
}

// extTextOut plays an EMR_EXTTEXTOUTW or EMR_EXTTEXTOUTA record ([MS-EMF]
// 2.3.5.8, 2.3.5.7): its EmrText at offset 36.
func (p *player) extTextOut(r *rec, wide bool) {
	ref := pointL(r, 36)
	n, offStr, opts := r.u32(44), r.u32(48), r.u32(52)
	rect := rectL(r, 56)
	offDx := r.u32(72)
	if r.bad {
		return
	}
	unit := uint32(1)
	if wide {
		unit = 2
	}
	if uint64(n)*uint64(unit) > uint64(len(r.b)) {
		r.bad = true
		return
	}
	if !p.passText(n) {
		return
	}
	defer p.dropText(n)
	raw := r.span(offStr, n*unit)
	if r.bad {
		return
	}
	var dx []float64
	if offDx != 0 {
		step := uint32(4)
		if opts&etoPDY != 0 {
			step = 8
		}
		// An array longer than the record is not read, and its size is not
		// formed in 32 bits, where it can wrap.
		var b []byte
		if uint64(n)*uint64(step) <= uint64(len(r.b)) {
			b = r.span(offDx, n*step)
		}
		if b != nil {
			dx = make([]float64, n)
			for i := range dx {
				if step == 8 && binary.LittleEndian.Uint32(b[uint32(i)*step+4:]) != 0 { //nolint:gosec // i < n, the array holds n*step bytes
					p.approximated("text whose characters step up or down is drawn on one line")
				}
				dx[i] = float64(int32(binary.LittleEndian.Uint32(b[uint32(i)*step:]))) //nolint:gosec // a signed spacing; i < n, the array holds n*step bytes
			}
		} else {
			// Without its spacing array the text takes the shaped advances.
			r.bad = false
		}
	}
	var t textRun
	if wide {
		s := make([]uint16, n)
		for i := range s {
			s[i] = binary.LittleEndian.Uint16(raw[2*i:])
		}
		t = utf16Run(s, dx)
	} else {
		t = byteRun(raw, p.dc.font.charset, dx)
	}
	var rp *box
	if rect.w() != 0 && rect.h() != 0 {
		rp = &rect
	}
	p.drawText(ref, t, opts, rp)
}

// textCost is the bytes a character of a text record costs the conversion's
// budget while the record is played, its glyphs aside: its rune, its unit, its
// spacing and its place.
const textCost = 64

// longText is the length from which a text record's characters are charged:
// those of a shorter one are a few hundred kilobytes, one record at a time.
const longText = 8192

// passText charges the n characters of a text record while it is played,
// reporting false and ending the conversion past the budget. dropText gives
// the charge back.
func (p *player) passText(n uint32) bool {
	if n < longText {
		return true
	}
	if b := limits.BudgetFrom(p.ctx); !b.Take(int64(n), textCost, "metafile text") {
		p.done, p.fatal = true, b.Err()
		return false
	}
	return true
}

// dropText gives back what [player.passText] charged.
func (p *player) dropText(n uint32) {
	if n >= longText {
		limits.BudgetFrom(p.ctx).Release(int64(n) * textCost)
	}
}

// smallTextOut plays an EMR_SMALLTEXTOUT record ([MS-EMF] 2.3.5.37): a
// string at a point, its clipping rectangle left out under ETO_NO_RECT and
// its characters one byte each under ETO_SMALL_CHARS.
func (p *player) smallTextOut(r *rec) {
	const (
		noRect     = 0x0100
		smallChars = 0x0200
	)
	ref := pointL(r, 8)
	n, opts := r.u32(16), r.u32(20)
	if r.bad {
		return
	}
	at := 36
	var rect *box
	if opts&noRect == 0 {
		b := rectL(r, 36)
		rect = &b
		at = 52
	}
	if uint64(n) > uint64(len(r.b)) {
		r.bad = true
		return
	}
	if !p.passText(n) {
		return
	}
	defer p.dropText(n)
	var t textRun
	if opts&smallChars != 0 {
		raw := r.bytes(at, int(n)) // fits int: at most the record's length
		t = byteRun(raw, p.dc.font.charset, nil)
	} else {
		raw := r.bytes(at, 2*int(n)) // fits int: at most twice the record's length
		s := make([]uint16, len(raw)/2)
		for i := range s {
			s[i] = binary.LittleEndian.Uint16(raw[2*i:])
		}
		t = utf16Run(s, nil)
	}
	if r.bad {
		return
	}
	p.drawText(ref, t, opts&^(noRect|smallChars), rect)
}

// gradientFill plays an EMR_GRADIENTFILL record ([MS-EMF] 2.3.5.12): its
// rectangles shade between their two vertices' colours, across or down;
// its triangles are filled with the mean of their vertices' colours.
func (p *player) gradientFill(r *rec) {
	nv, nt, mode := r.u32(24), r.u32(28), r.u32(32)
	if uint64(nv)*16+uint64(nt)*12 > uint64(len(r.b)) {
		r.bad = true
		return
	}
	type vertex struct {
		at pt
		c  typeset.Color
	}
	vs := make([]vertex, nv)
	for i := range vs {
		o := 36 + 16*i
		vs[i] = vertex{
			at: pt{X: float64(r.i32(o)), Y: float64(r.i32(o + 4))},
			c:  typeset.Color{R: float64(r.u16(o+8)) / 0xFF00, G: float64(r.u16(o+10)) / 0xFF00, B: float64(r.u16(o+12)) / 0xFF00, A: 1},
		}
		vs[i].c.R, vs[i].c.G, vs[i].c.B = min(vs[i].c.R, 1), min(vs[i].c.G, 1), min(vs[i].c.B, 1)
	}
	base := 36 + 16*len(vs)
	m := p.matrix()
	if mode == 2 && nt > 0 {
		p.approximated("a triangle of a gradient is drawn in one colour")
	}
	for i := range int(nt) { // fits int: at most len(r.b)/12, checked above
		if p.canceled(i) {
			return
		}
		if mode == 2 {
			o := base + 12*i
			a, b, c := r.u32(o), r.u32(o+4), r.u32(o+8)
			if a >= nv || b >= nv || c >= nv {
				p.skipped("EMF gradient")
				continue
			}
			va, vb, vc := vs[a], vs[b], vs[c]
			mean := typeset.Color{R: (va.c.R + vb.c.R + vc.c.R) / 3, G: (va.c.G + vb.c.G + vc.c.G) / 3, B: (va.c.B + vb.c.B + vc.c.B) / 3, A: 1}
			d := p.devicePoints(m, []pt{va.at, vb.at, vc.at})
			if d == nil {
				return
			}
			p.paint(&typeset.Path{Ops: polyOps(d, true), Fill: &typeset.Fill{Color: mean}})
			continue
		}
		o := base + 8*i
		a, b := r.u32(o), r.u32(o+4)
		if a >= nv || b >= nv {
			p.skipped("EMF gradient")
			continue
		}
		va, vb := vs[a], vs[b]
		bx := box{va.at.X, va.at.Y, vb.at.X, vb.at.Y}
		ops := p.boxPath(bx.norm())
		if ops == nil {
			return
		}
		from, to := apply(m, va.at), apply(m, pt{X: vb.at.X, Y: va.at.Y})
		if mode == 1 {
			to = apply(m, pt{X: va.at.X, Y: vb.at.Y})
		}
		if from == to {
			p.paint(&typeset.Path{Ops: ops, Fill: &typeset.Fill{Color: va.c}})
			continue
		}
		p.paint(&typeset.Path{Ops: ops, Fill: &typeset.Fill{Shading: &typeset.Shading{
			Kind: typeset.Axial, From: from, To: to,
			Stops:     []typeset.ColorStop{{Offset: 0, Color: va.c}, {Offset: 1, Color: vb.c}},
			Transform: typeset.Identity,
		}}})
	}
}
