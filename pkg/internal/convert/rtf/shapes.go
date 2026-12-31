package rtf

import (
	"encoding/xml"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// shape is a drawing object being read (RTF 1.9.1, Word 97 through Word
// 2007 RTF for Drawing Objects): the properties its \sp groups name, those
// of an Office drawing (MS-ODRAW, 2.3), its place and its content.
type shape struct {
	group  bool
	outer  *shape
	left   int32
	top    int32
	right  int32
	bottom int32
	z      int32
	relH   string
	relV   string
	ignoreH, ignoreV,
	below bool
	wrap, sides int
	props       map[string]string
	name        string
	picture     string
	blocks      []*ooxml.Element
	boxed       bool
	kids        []*ooxml.Element
	// held is what the memory budget holds for props.
	held int64
}

// propCost is what a property of a shape costs the memory budget: its place
// among the others. Its name and its value are charged as they are read.
const propCost = 128

// setProp sets a property of s.
func (r *reader) setProp(s *shape, name, value string) {
	if _, ok := s.props[name]; !ok {
		if err := r.mem.Charge(propCost, "properties of a shape"); err != nil {
			r.fail(err)
			return
		}
		s.held += propCost
	}
	if s.props == nil {
		s.props = map[string]string{}
	}
	s.props[name] = value
}

// openShape starts a shape or a group of shapes.
func (r *reader) openShape(group bool) {
	g := r.group()
	if g.dest != inBody && g.dest != inShape {
		r.skip()
		return
	}
	s := &shape{group: group, outer: r.shape, relH: "text", relV: "text", wrap: 3}
	if g.dest == inBody {
		s.outer = nil
	}
	outer := r.shape
	r.shape = s
	g.dest = inShape
	r.onClose(func() {
		r.shape = outer
		e := r.shapeElem(s)
		s.props = nil
		r.mem.Release(s.held)
		switch {
		case e == nil:
		case s.outer != nil:
			s.outer.kids = append(s.outer.kids, e)
		default:
			r.pictures++
			r.addElem(r.el("pict", e))
		}
	})
}

func (r *reader) shapeDest(w string) bool {
	g := r.group()
	switch w {
	case "picprop":
		if g.dest != inPicture {
			return false
		}
		p := r.picture
		outer := r.shape
		s := &shape{props: p.props}
		r.shape = s
		g.dest = inShape
		r.onClose(func() {
			r.shape = outer
			p.props, p.held = s.props, p.held+s.held
		})
		return true
	case "sp":
		if g.dest != inShape || r.shape == nil {
			return false
		}
		r.shape.name = ""
	case "sn":
		if g.dest != inShape || r.shape == nil {
			return false
		}
		s := r.shape
		r.gather(func(v string) { s.name = v })
	case "sv":
		if g.dest != inShape || r.shape == nil {
			return false
		}
		s := r.shape
		name := s.name
		if name == "pib" || name == "fillBlip" {
			// The value is a picture.
			kept := s.picture
			s.picture = ""
			r.onClose(func() {
				if name == "fillBlip" {
					r.setProp(s, "fillBlip", s.picture)
					s.picture = kept
				} else if s.picture == "" {
					s.picture = kept
				}
			})
			return true
		}
		r.gather(func(v string) { r.setProp(s, name, v) })
	case "shptxt":
		if g.dest != inShape || r.shape == nil {
			return false
		}
		s := r.shape
		s.boxed = true
		g.char, g.slot, g.font = r.plain(), -1, r.defFont[0]
		r.push(&story{kind: boxStory}, func(blocks []*ooxml.Element) { s.blocks = append(s.blocks, blocks...) })
	default:
		r.skip()
	}
	return true
}

func (r *reader) shapeWord(w string, v int) {
	s := r.shape
	if s == nil {
		return
	}
	n := clamp32(v)
	switch w {
	case "shpleft":
		s.left = n
	case "shptop":
		s.top = n
	case "shpright":
		s.right = n
	case "shpbottom":
		s.bottom = n
	case "shpz":
		s.z = n
	case "shpbxpage":
		s.relH = "page"
	case "shpbxmargin":
		s.relH = "margin"
	case "shpbxcolumn":
		s.relH = "text"
	case "shpbypage":
		s.relV = "page"
	case "shpbymargin":
		s.relV = "margin"
	case "shpbypara":
		s.relV = "text"
	case "shpbxignore":
		s.ignoreH = true
	case "shpbyignore":
		s.ignoreV = true
	case "shpwr":
		s.wrap = v
	case "shpwrk":
		s.sides = v
	case "shpfblwtxt":
		s.below = v != 0
	}
}

func propInt(v string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n > 1<<40 || n < -1<<40 {
		return 0
	}
	return n
}

func (s *shape) int(name string, def int64) int64 {
	if v, ok := s.props[name]; ok {
		return propInt(v)
	}
	return def
}

func (s *shape) on(name string, def bool) bool {
	if v, ok := s.props[name]; ok {
		return propInt(v) != 0
	}
	return def
}

// bgr returns a color of an Office drawing (MS-ODRAW, 2.2.2) as VML names
// it.
func bgr(v int64) string {
	c := uint32(v & 0xFFFFFF)
	return "#" + hexColor(c&0xFF<<16|c&0xFF00|c>>16)
}

func pt(twips int32) string { return strconv.FormatFloat(float64(twips)/20, 'f', -1, 64) + "pt" }

// ptEMU returns a length in English Metric Units in points.
func ptEMU(v int64) string { return strconv.FormatFloat(float64(v)/12700, 'f', 3, 64) + "pt" }

// shapeElem returns the VML element (ECMA-376 Part 4, 14.1) that says what
// s says, nil for one that is hidden.
func (r *reader) shapeElem(s *shape) *ooxml.Element {
	if s.on("fHidden", false) {
		return nil
	}
	var css []string
	style := func(k, v string) { css = append(css, k+":"+v) }
	if s.outer != nil {
		style("position", "absolute")
		x, y := s.int("relLeft", 0), s.int("relTop", 0)
		x1, y1 := s.int("relRight", 0), s.int("relBottom", 0)
		if s.group && s.outer != nil && s.props["relLeft"] == "" {
			x, y, x1, y1 = int64(s.left), int64(s.top), int64(s.right), int64(s.bottom)
		}
		x, y, x1, y1 = upright(x, y, x1, y1, s.int("rotation", 0))
		style("left", strconv.FormatInt(x, 10))
		style("top", strconv.FormatInt(y, 10))
		style("width", strconv.FormatInt(x1-x, 10))
		style("height", strconv.FormatInt(y1-y, 10))
	} else {
		s.left, s.top, s.right, s.bottom = upright(s.left, s.top, s.right, s.bottom, s.int("rotation", 0))
		r.placeShape(s, style)
	}
	if v := s.int("rotation", 0); v != 0 {
		style("rotation", strconv.FormatFloat(float64(v)/65536, 'f', 3, 64))
	}
	flip := ""
	if s.on("fFlipH", false) || s.on("fRelFlipH", false) {
		flip = "x"
	}
	if s.on("fFlipV", false) || s.on("fRelFlipV", false) {
		flip += "y"
	}
	if flip != "" {
		style("flip", flip)
	}
	if a := s.int("anchorText", 0); a > 0 && a < 6 {
		style("v-text-anchor", [...]string{"top", "middle", "bottom", "top-center", "middle-center", "bottom-center"}[a])
	}
	v := func(local string, kv ...string) *ooxml.Element { return setAttrs(r.ns(ooxml.NSV, local), kv...) }
	e := v("shape")
	set := func(k, v string) { e.Attrs = append(e.Attrs, attr(k, v)) }
	add := func(k *ooxml.Element) { e.Children = append(e.Children, k) }
	if s.group {
		e.Local = "group"
		x, y := s.int("groupLeft", int64(s.left)), s.int("groupTop", int64(s.top))
		x1, y1 := s.int("groupRight", int64(s.right)), s.int("groupBottom", int64(s.bottom))
		set("coordorigin", strconv.FormatInt(x, 10)+","+strconv.FormatInt(y, 10))
		set("coordsize", strconv.FormatInt(max(x1-x, 1), 10)+","+strconv.FormatInt(max(y1-y, 1), 10))
		e.Children = append(e.Children, s.kids...)
	} else {
		r.outline(s, e)
	}
	set("style", strings.Join(css, ";"))
	if alt := s.props["wzDescription"]; alt != "" {
		set("alt", alt)
	}
	if s.group {
		r.wrapElem(s, add)
		return e
	}
	kind := s.int("shapeType", 1)
	line := kind == 20 || kind >= 32 && kind <= 40
	pic := s.picture != ""
	filled := s.on("fFilled", !line && !pic) && kind != 75
	if filled {
		set("filled", "t")
		set("fillcolor", bgr(s.int("fillColor", 0xFFFFFF)))
		fill := v("fill")
		if o := s.int("fillOpacity", 65536); o < 65536 {
			fill.Attrs = append(fill.Attrs, attr("opacity", strconv.FormatInt(max(o, 0), 10)+"f"))
		}
		switch t := s.int("fillType", 0); {
		case t >= 4 && t <= 7:
			fill.Attrs = append(fill.Attrs, attr("type", "gradient"), attr("color2", bgr(s.int("fillBackColor", 0xFFFFFF))),
				attr("angle", strconv.FormatInt(s.int("fillAngle", 0)/65536, 10)), attr("focus", strconv.FormatInt(s.int("fillFocus", 0), 10)+"%"))
		case (t == 2 || t == 3) && s.props["fillBlip"] != "":
			fill.Attrs = append(fill.Attrs, attr("type", [...]string{"tile", "frame"}[t-2]), relAttr("id", s.props["fillBlip"]))
		}
		add(fill)
	} else {
		set("filled", "f")
	}
	if s.on("fLine", !pic && s.int("shapeType", 1) != 75) {
		set("stroked", "t")
		set("strokecolor", bgr(s.int("lineColor", 0)))
		set("strokeweight", ptEMU(max(s.int("lineWidth", 9525), hairline)))
		stroke := v("stroke")
		if d := s.int("lineDashing", 0); d > 0 && d < int64(len(dashNames)) {
			stroke.Attrs = append(stroke.Attrs, attr("dashstyle", dashNames[d]))
		}
		arrows := [...]string{"", "block", "classic", "diamond", "oval", "open"}
		if a := s.int("lineStartArrowhead", 0); a > 0 && a < int64(len(arrows)) {
			stroke.Attrs = append(stroke.Attrs, attr("startarrow", arrows[a]))
		}
		if a := s.int("lineEndArrowhead", 0); a > 0 && a < int64(len(arrows)) {
			stroke.Attrs = append(stroke.Attrs, attr("endarrow", arrows[a]))
		}
		add(stroke)
	} else {
		set("stroked", "f")
	}
	if s.on("fShadow", false) {
		add(v("shadow", "on", "t", "color", bgr(s.int("shadowColor", 0x808080)),
			"offset", ptEMU(s.int("shadowOffsetX", 25400))+","+ptEMU(s.int("shadowOffsetY", 25400))))
	}
	if pic {
		img := v("imagedata")
		img.Attrs = append(img.Attrs, relAttr("id", s.picture))
		for _, c := range [...][2]string{{"cropFromTop", "croptop"}, {"cropFromLeft", "cropleft"}, {"cropFromBottom", "cropbottom"}, {"cropFromRight", "cropright"}} {
			if n := s.int(c[0], 0); n != 0 {
				img.Attrs = append(img.Attrs, attr(c[1], strconv.FormatInt(n, 10)+"f"))
			}
		}
		add(img)
	}
	if t := s.props["gtextUNICODE"]; t != "" && kind >= 136 && kind <= 175 {
		font := s.props["gtextFont"]
		add(v("path", "textpathok", "t"))
		add(v("textpath", "on", "t", "fitshape", "t", "string", t, "style", "font-family:\""+font+"\";font-size:"+strconv.FormatInt(max(s.int("gtextSize", 36<<16)/65536, 1), 10)+"pt"))
	}
	// The text of a picture that is an embedded object is the picture again,
	// at the size of its line: the frame's own is the one Word shows.
	again := kind == 75 && pic && !slices.ContainsFunc(s.blocks, func(e *ooxml.Element) bool { return e.Find(ooxml.NSW, "t") != nil })
	if s.boxed && len(s.blocks) > 0 && !again {
		box := v("textbox", "inset", strings.Join([]string{
			ptEMU(s.int("dxTextLeft", 91440)), ptEMU(s.int("dyTextTop", 45720)), ptEMU(s.int("dxTextRight", 91440)), ptEMU(s.int("dyTextBottom", 45720)),
		}, ","))
		var css []string
		switch s.int("txflTextFlow", 0) {
		case 1, 3:
			css = append(css, "layout-flow:vertical")
		case 2:
			css = append(css, "layout-flow:vertical", "mso-layout-flow-alt:bottom-to-top")
		}
		if s.on("fFitShapeToText", false) {
			css = append(css, "mso-fit-shape-to-text:t")
		}
		if len(css) > 0 {
			box.Attrs = append(box.Attrs, attr("style", strings.Join(css, ";")))
		}
		box.Children = []*ooxml.Element{r.el("txbxContent", s.blocks...)}
		add(box)
	}
	r.wrapElem(s, add)
	return e
}

// upright returns the rectangle of a shape before its rotation, in 65,536ths
// of a degree: one turned nearer to a quarter turn than to none states its
// place with its sides swapped (MS-ODRAW, 2.2.46).
func upright[N int32 | int64](left, top, right, bottom N, rotation int64) (N, N, N, N) {
	const quarter = 90 << 16
	turn := (rotation%(2*quarter) + 2*quarter) % (2 * quarter)
	if turn < quarter/2 || turn >= quarter+quarter/2 {
		return left, top, right, bottom
	}
	x, y, w, h := (left+right)/2, (top+bottom)/2, bottom-top, right-left
	return x - w/2, y - h/2, x + w - w/2, y + h - h/2
}

// hairline is the width a line of width 0 is drawn with, in English Metric
// Units: a quarter of a point.
const hairline = 3175

// dashNames are the values of lineDashing (MS-ODRAW, 2.4.17) as VML names
// them.
var dashNames = [...]string{"solid", "shortdash", "shortdot", "shortdashdot", "shortdashdotdot", "dot", "dash", "longdash", "dashdot", "longdashdot", "longdashdotdot"}

// placeShape states where a shape that is in no group is.
func (r *reader) placeShape(s *shape, style func(k, v string)) {
	if s.on("fPseudoInline", false) {
		style("width", pt(s.right-s.left))
		style("height", pt(s.bottom-s.top))
		return
	}
	style("position", "absolute")
	style("margin-left", pt(s.left))
	style("margin-top", pt(s.top))
	style("width", pt(s.right-s.left))
	style("height", pt(s.bottom-s.top))
	z := num(max(s.z, 1))
	if s.below || s.on("fBehindDocument", false) {
		// Below 0 whatever the order: from 0 up a shape is in front.
		z = num(min(max(s.z, 1), ooxml.VMLBehind-1) - ooxml.VMLBehind)
	}
	style("z-index", z)
	relH, relV := s.relH, s.relV
	// The words say "ignore" where the properties say more.
	if n := s.int("posrelh", 2); s.props["posrelh"] != "" && n >= 0 {
		relH = [...]string{"margin", "page", "text", "char", "left-margin-area", "right-margin-area", "inner-margin-area", "outer-margin-area"}[min(n, 7)]
	} else if s.ignoreH && s.props["posrelh"] == "" {
		relH = "text"
	}
	if n := s.int("posrelv", 2); s.props["posrelv"] != "" && n >= 0 {
		relV = [...]string{"margin", "page", "text", "line", "top-margin-area", "bottom-margin-area", "inner-margin-area", "outer-margin-area"}[min(n, 7)]
	} else if s.ignoreV && s.props["posrelv"] == "" {
		relV = "text"
	}
	style("mso-position-horizontal-relative", relH)
	style("mso-position-vertical-relative", relV)
	if n := s.int("posh", 0); n > 0 && n < 6 {
		style("mso-position-horizontal", [...]string{"", "left", "center", "right", "inside", "outside"}[n])
	}
	if n := s.int("posv", 0); n > 0 && n < 6 {
		style("mso-position-vertical", [...]string{"", "top", "center", "bottom", "inside", "outside"}[n])
	}
	for _, d := range [...][2]string{{"dxWrapDistLeft", "left"}, {"dyWrapDistTop", "top"}, {"dxWrapDistRight", "right"}, {"dyWrapDistBottom", "bottom"}} {
		if v, ok := s.props[d[0]]; ok {
			style("mso-wrap-distance-"+d[1], ptEMU(propInt(v)))
		}
	}
	for _, p := range [...][3]string{{"pctHoriz", "mso-width-percent", "sizerelh"}, {"pctVert", "mso-height-percent", "sizerelv"}} {
		if n := s.int(p[0], 0); n > 0 {
			style(p[1], strconv.FormatInt(n, 10))
			if rel := s.int(p[2], 1); rel == 0 {
				style(strings.TrimSuffix(p[1], "percent")+"relative", "margin")
			}
		}
	}
	if s.int("WrapText", 0) == 2 {
		style("mso-wrap-style", "none")
	}
}

// wrapElem adds the w10:wrap of a shape the text runs around.
func (r *reader) wrapElem(s *shape, add func(*ooxml.Element)) {
	if s.outer != nil {
		return
	}
	kind := map[int]string{1: "topAndBottom", 2: "square", 4: "tight", 5: "through"}[s.wrap]
	if kind == "" {
		return
	}
	e := setAttrs(r.ns(ooxml.NSW10, "wrap"), "type", kind)
	if side := [...]string{"", "left", "right", "largest"}[max(0, min(s.sides, 3))]; side != "" {
		e.Attrs = append(e.Attrs, attr("side", side))
	}
	add(e)
}

// outline states the geometry of a shape: that of its type, or its own
// path.
func (r *reader) outline(s *shape, e *ooxml.Element) {
	kind := s.int("shapeType", 1)
	switch {
	case s.picture != "":
		kind = 75
	case s.boxed && kind == 202:
		kind = 202
	}
	if path, w, h := s.path(); path != "" {
		r.fail(r.story.charge.text.Add(len(path)))
		e.Attrs = append(e.Attrs, attr("path", path), attr("coordsize", strconv.FormatInt(w, 10)+","+strconv.FormatInt(h, 10)),
			attr("coordorigin", strconv.FormatInt(s.int("geoLeft", 0), 10)+","+strconv.FormatInt(s.int("geoTop", 0), 10)))
		return
	}
	if kind == 1 || kind == 202 {
		e.Local = "rect"
		return
	}
	e.Attrs = append(e.Attrs, xml.Attr{Name: xml.Name{Space: ooxml.NSO, Local: "spt"}, Value: strconv.FormatInt(kind, 10)})
	var adj []string
	last := 0
	for i := range 10 {
		name := "adjustValue"
		if i > 0 {
			name = "adjust" + strconv.Itoa(i+1) + "Value"
		}
		v, ok := s.props[name]
		if ok {
			v, last = strconv.FormatInt(propInt(v), 10), i+1
		}
		adj = append(adj, v)
	}
	if last > 0 {
		e.Attrs = append(e.Attrs, attr("adj", strings.Join(adj[:last], ",")))
	}
}

// path returns the outline pVerticies and pSegmentInfo draw (MS-ODRAW,
// 2.3.6.6 and 2.3.6.8) as a VML path in a space of w by h units, "" for a
// shape without one.
func (s *shape) path() (string, int64, int64) {
	points := array(s.props["pVerticies"]) // the specification's spelling
	if points == "" {
		return "", 0, 0
	}
	segments := array(s.props["pSegmentInfo"])
	w, h := max(s.int("geoRight", 21600)-s.int("geoLeft", 0), 1), max(s.int("geoBottom", 21600)-s.int("geoTop", 0), 1)
	var b strings.Builder
	point := func() bool {
		if points == "" {
			return false
		}
		var p string
		p, points, _ = strings.Cut(points, ";")
		x, y, _ := strings.Cut(strings.Trim(p, "()"), ",")
		b.WriteString(strconv.FormatInt(propInt(x), 10) + "," + strconv.FormatInt(propInt(y), 10) + " ")
		return true
	}
	if segments == "" {
		b.WriteString("m")
		point()
		b.WriteString("l")
		for point() {
		}
		b.WriteString("e")
		return b.String(), w, h
	}
	for v := range strings.SplitSeq(segments, ";") {
		n := propInt(v)
		count := int(n & 0x1FFF) // fits int: masked to 13 bits
		switch n >> 13 & 7 {
		case 0: // lines
			if n&0x1FFF == 0 {
				count = 1
			}
			for range count {
				b.WriteString("l")
				if !point() {
					break
				}
			}
		case 1: // curves
			for i := range 3 * max(count, 1) {
				if i%3 == 0 {
					b.WriteString("c")
				}
				if !point() {
					break
				}
			}
		case 2:
			b.WriteString("m")
			point()
		case 3:
			b.WriteString("x")
		case 4:
			b.WriteString("e")
		case 5:
			switch n >> 8 & 0x1F {
			case 0xA:
				b.WriteString("nf")
			case 0xB:
				b.WriteString("ns")
			}
		}
	}
	return b.String(), w, h
}

// array returns the elements of a property that is an array, between
// semicolons, without their size and their count before them.
func array(v string) string {
	_, v, _ = strings.Cut(v, ";")
	_, v, _ = strings.Cut(v, ";")
	return strings.TrimSuffix(v, ";")
}

// openBackground reads the shape whose fill is the page's background.
func (r *reader) openBackground() {
	s := &shape{}
	outer := r.shape
	r.group().dest = inShape
	r.shape = s
	r.onClose(func() {
		r.shape = outer
		if len(s.kids) > 0 {
			for _, a := range s.kids[0].Attrs {
				if a.Name.Local == "fillcolor" {
					r.backing = strings.TrimPrefix(a.Value, "#")
				}
			}
		}
	})
}
