package rtf

import (
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// drawing is a drawing object of Word 6 being read (RTF 1.9.1, Word 6.0 and
// Word 95 RTF for Drawing Objects), each of its primitives made the shape
// that says the same.
type drawing struct {
	relH, relV string
	z          int32
	shape      *shape
	points     [][2]int32
	hollow     bool
	fill, line [3]int32
	pattern    int
	x, y, w, h int32
	// origins are those of the groups open, each from the one around it, and
	// origin is their sum, which the primitives are placed from.
	origins [][2]int32
	origin  [2]int64
	grouped bool
	// waiting are the text boxes whose text starts another primitive, which
	// end with the drawing.
	waiting []*drawing
}

// pointCost is what a point of a drawing costs the memory budget.
const pointCost = 8

// drawingCost is what a primitive that waits for its drawing to end costs the
// memory budget.
const drawingCost = 1024

// drawingKinds are the control words that start a primitive, with its shape
// type (MS-ODRAW, 2.4.24).
var drawingKinds = map[string]int64{
	"dpline": 20, "dprect": 1, "dpellipse": 3, "dparc": 19, "dptxbx": 202, "dppolyline": 0, "dppolygon": 0, "dpcallout": 0,
}

func (r *reader) openDrawing() {
	g := r.group()
	if g.dest != inBody {
		r.skip()
		return
	}
	d := &drawing{relH: "text", relV: "text"}
	outer := r.drawing
	r.drawing = d
	g.dest = inDrawing
	r.onClose(func() {
		last := r.drawing
		for _, d := range last.waiting {
			r.drawing = d
			r.endPrimitive()
		}
		r.drawing = last
		r.endPrimitive()
		r.drawing = outer
	})
}

// clampSum returns the sum of a and b within the bits of a parameter.
func clampSum(a int64, b int32) int32 {
	return int32(max(-1<<29, min(a+int64(b), 1<<29))) //nolint:gosec // clamped on the line
}

// endPrimitive adds the shape of the primitive read.
func (r *reader) endPrimitive() {
	d := r.drawing
	s := d.shape
	if s == nil {
		return
	}
	d.shape = nil
	x, y := clampSum(d.origin[0], d.x), clampSum(d.origin[1], d.y)
	s.left, s.top, s.right, s.bottom, s.z = x, y, x+d.w, y+d.h, d.z
	s.relH, s.relV, s.wrap = d.relH, d.relV, 3
	// Without a place among the others a drawing lies under the text.
	s.below = d.z == 0
	set := func(k string, v int64) { s.props[k] = strconv.FormatInt(v, 10) }
	bgr := func(c [3]int32) int64 { return int64(c[0]&0xFF) | int64(c[1]&0xFF)<<8 | int64(c[2]&0xFF)<<16 }
	if d.pattern > 0 {
		set("fFilled", 1)
		set("fillColor", bgr(d.fill))
	} else {
		set("fFilled", 0)
	}
	if d.hollow {
		set("fLine", 0)
	} else {
		set("lineColor", bgr(d.line))
	}
	switch kind := s.int("shapeType", 0); {
	case kind == 20 && len(d.points) > 1:
		if d.points[1][0] < d.points[0][0] {
			set("fFlipH", 1)
		}
		if d.points[1][1] < d.points[0][1] {
			set("fFlipV", 1)
		}
	case kind == 0:
		if len(d.points) < 2 {
			return
		}
		v := []byte("8;" + strconv.Itoa(len(d.points)))
		for _, p := range d.points {
			v = append(v, ";("+num(p[0])+","+num(p[1])+")"...)
		}
		r.fail(r.other.text.Add(len(v)))
		s.props["pVerticies"] = string(v)
		set("geoRight", int64(max(d.w, 1)))
		set("geoBottom", int64(max(d.h, 1)))
	}
	if e := r.shapeElem(s); e != nil {
		r.addElem(r.el("pict", e))
	}
}

// drawingText starts the text of a text box.
func (r *reader) drawingText() bool {
	d := r.drawing
	if d == nil || d.shape == nil || r.group().dest != inDrawing {
		return false
	}
	s := d.shape
	s.boxed = true
	r.group().char, r.group().slot, r.group().font = r.plain(), -1, r.defFont[0]
	r.push(&story{kind: boxStory}, func(blocks []*ooxml.Element) { s.blocks = append(s.blocks, blocks...) })
	return true
}

func (r *reader) drawingWord(w string, v int) {
	d := r.drawing
	n := clamp32(v)
	if kind, ok := drawingKinds[w]; ok {
		next := drawing{relH: d.relH, relV: d.relV, z: d.z, origins: d.origins, origin: d.origin, waiting: d.waiting}
		if r.story.kind == boxStory && d.shape != nil && r.group().dest == inBody {
			// The text of the box goes on.
			if next.waiting = room(r, d.waiting, drawingCost, "primitives of a drawing"); r.err != nil {
				return
			}
			next.waiting = append(next.waiting, d)
			d = &drawing{}
			r.drawing = d
		} else {
			r.endPrimitive()
			next.points = d.points[:0]
		}
		*d = next
		d.shape = &shape{props: map[string]string{"shapeType": strconv.FormatInt(kind, 10)}}
		return
	}
	switch w {
	case "dobxpage":
		d.relH = "page"
	case "dobxmargin":
		d.relH = "margin"
	case "dobxcolumn":
		d.relH = "text"
	case "dobypage":
		d.relV = "page"
	case "dobymargin":
		d.relV = "margin"
	case "dobypara":
		d.relV = "text"
	case "dodhgt":
		d.z = n
	case "dpgroup":
		r.endPrimitive()
		d.grouped = true
	case "dpendgroup":
		r.endPrimitive()
		if n := len(d.origins); n > 0 {
			o := d.origins[n-1]
			d.origins = d.origins[:n-1]
			d.origin[0], d.origin[1] = d.origin[0]-int64(o[0]), d.origin[1]-int64(o[1])
		}
	case "dproundr":
		if d.shape != nil {
			d.shape.props["shapeType"] = "2"
		}
	case "dpx":
		d.x = n
	case "dpy":
		d.y = n
	case "dpxsize":
		d.w = max(n, 0)
	case "dpysize":
		if d.h = max(n, 0); d.grouped {
			d.grouped = false
			if d.origins = room(r, d.origins, pointCost, "open groups of a drawing"); r.err == nil {
				d.origins = append(d.origins, [2]int32{d.x, d.y})
				d.origin[0], d.origin[1] = d.origin[0]+int64(d.x), d.origin[1]+int64(d.y)
			}
		}
	case "dpptx":
		if d.points = room(r, d.points, pointCost, "points of a drawing"); r.err == nil {
			d.points = append(d.points, [2]int32{n, 0})
		}
	case "dppty":
		if k := len(d.points); k > 0 {
			d.points[k-1][1] = n
		}
	case "dptxbxmar":
		if d.shape != nil {
			for _, k := range [...]string{"dxTextLeft", "dyTextTop", "dxTextRight", "dyTextBottom"} {
				d.shape.props[k] = emu(max(n, 0))
			}
		}
	case "dplinehollow":
		d.hollow = true
	case "dplinew":
		if d.shape != nil {
			d.shape.props["lineWidth"] = emu(max(n, 0))
		}
	case "dplinecor":
		d.line[0] = n
	case "dplinecog":
		d.line[1] = n
	case "dplinecob":
		d.line[2] = n
	case "dplinedash", "dplinedot", "dplinedado", "dplinedadodo":
		if d.shape != nil {
			d.shape.props["lineDashing"] = map[string]string{"dplinedash": "6", "dplinedot": "5", "dplinedado": "8", "dplinedadodo": "10"}[w]
		}
	case "dpaendsol", "dpaendhol", "dpastartsol", "dpastarthol":
		if d.shape != nil {
			d.shape.props[map[byte]string{'e': "lineEndArrowhead", 's': "lineStartArrowhead"}[w[3]]] = "1"
		}
	case "dpfillpat":
		d.pattern = v
	case "dpfillbgcr":
		d.fill[0] = n
	case "dpfillbgcg":
		d.fill[1] = n
	case "dpfillbgcb":
		d.fill[2] = n
	}
}
