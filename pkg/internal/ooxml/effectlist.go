package ooxml

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/officefx"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// EffectList is an effect list read for drawing: the effects the
// converters draw, and the names of the members they do not, for their
// warnings.
type EffectList struct {
	// Effects holds the members to draw. Its Rules is left to the caller.
	Effects css.OfficeEffects
	// Undrawn names, for the warnings, each kind of member left out, in
	// document order, at most once: "fill overlay" (of a fill other than a
	// solid one whose colour resolves), "effect container". A shadow or a
	// glow without a colour that resolves, and a preset shadow without its
	// prst, are left out unnamed.
	Undrawn []string
}

// Empty reports whether the list draws nothing and leaves nothing out.
func (l *EffectList) Empty() bool {
	return l.Effects == (css.OfficeEffects{}) && len(l.Undrawn) == 0
}

// ParseEffectList reads the effects of a shape or a picture: the effect
// list of its properties spPr (ECMA-376 Part 1, 20.1.8.26 effectLst; an
// empty one means none), else the theme's effect style that its style's
// effectRef names (20.1.4.2.7, idx 1 or more into 20.1.4.1.12
// effectStyleLst), phClr standing for the reference's colour. An effect
// container (20.1.8.25 effectDag) is left out whole.
func ParseEffectList(spPr, style *Element, theme *Theme) EffectList {
	var l EffectList
	resolve := themeResolver(theme, nil)
	lst := spPr.Child(NSA, "effectLst")
	dag := spPr.Child(NSA, "effectDag")
	if lst == nil && dag == nil {
		ref := style.Child(NSA, "effectRef")
		idx, ok := Int(attrOr(ref, "idx"))
		if !ok || theme == nil || idx < 1 || idx > len(theme.EffectStyles) {
			return l
		}
		st := theme.EffectStyles[idx-1]
		lst, dag = st.Child(NSA, "effectLst"), st.Child(NSA, "effectDag")
		if c, ok := DrawingColor(ref, resolve); ok {
			resolve = themeResolver(theme, &c)
		}
	}
	if dag != nil {
		if len(dag.Kids()) > 0 {
			l.Undrawn = append(l.Undrawn, "effect container")
		}
		return l
	}
	for _, e := range lst.Kids() {
		if e.Space != NSA {
			continue
		}
		l.read(e, e.Local, func(e *Element) (css.Color, bool) { return DrawingColor(e, resolve) }, e.Attr)
	}
	return l
}

// GroupEffectsUndrawn is the warning for a group whose properties
// [HasGroupEffects] reports.
const GroupEffectsUndrawn = "the effects and 3-D scene of a group of shapes are not drawn"

// HasGroupEffects reports effects, or a 3-D scene seen otherwise than from
// the front, in a group's properties grpSpPr (ECMA-376 Part 1,
// 20.1.2.2.22): they apply to its members drawn together, which the
// converters do not.
func HasGroupEffects(grpSpPr *Element) bool {
	for _, n := range []string{"effectLst", "effectDag"} {
		if len(grpSpPr.Child(NSA, n).Kids()) > 0 {
			return true
		}
	}
	cam := grpSpPr.Child(NSA, "scene3d").Child(NSA, "camera")
	return cam != nil && (attrOr(cam, "prst") != "orthographicFront" || cam.Child(NSA, "rot") != nil)
}

// ParseTextEffects reads the effects of a WordprocessingML run's
// properties rPr: w14:glow, w14:shadow and w14:reflection (MS-DOCX,
// 2.6.1.4, 2.6.1.27, 2.6.1.24), their attributes and colours those of
// the DrawingML effects they mirror. A w14 colour's alpha is the
// colour's transparency, the complement of a DrawingML alpha.
func ParseTextEffects(rPr *Element, theme *Theme) EffectList {
	var l EffectList
	resolve := themeResolver(theme, nil)
	color := func(e *Element) (css.Color, bool) {
		for _, c := range e.Kids() {
			if c.Space != NSW14 {
				continue
			}
			if col, ok := DrawingColorChoice(w14Color(c), resolve); ok {
				return col, true
			}
		}
		return css.Color{}, false
	}
	for _, e := range rPr.Kids() {
		if e.Space != NSW14 {
			continue
		}
		switch e.Local {
		case "glow", "shadow", "reflection":
			local := e.Local
			if local == "shadow" {
				local = "outerShdw"
			}
			l.read(e, local, color, func(name string) (string, bool) { return e.AttrNS(NSW14, name) })
		}
	}
	return l
}

// ParseTextPaint reads how a WordprocessingML run's properties rPr paint
// its glyphs: w14:textFill (MS-DOCX, 2.6.1.29) unfilled, a solid colour,
// returned as solid, or a gradient of DrawingML stops along a linear
// angle (ECMA-376 Part 1, 20.1.8.33 gradFill, 20.1.8.41 lin), and
// w14:textOutline (2.6.1.30), a line of its width w in its solid colour,
// or in that of the first stop its gradient lists. paint is nil unless the
// glyphs are unfilled, outlined or filled with a gradient of two stops or
// more; solid is nil unless the fill is a solid colour that resolves; sampled
// reports a gradient of more stops than a shading holds, which paint holds as
// many of the colours of. A path gradient is read as linear, top to bottom.
func ParseTextPaint(rPr *Element, theme *Theme) (paint *css.OfficeTextPaint, solid *css.Color, sampled bool) {
	resolve := themeResolver(theme, nil)
	color := func(e *Element) (css.Color, bool) {
		for _, c := range e.Kids() {
			if c.Space != NSW14 {
				continue
			}
			if col, ok := DrawingColorChoice(w14Color(c), resolve); ok {
				return col, true
			}
		}
		return css.Color{}, false
	}
	var p css.OfficeTextPaint
	set := false
	if f := rPr.Child(NSW14, "textFill"); f != nil {
		switch {
		case f.Child(NSW14, "noFill") != nil:
			p.NoFill, set = true, true
		case f.Child(NSW14, "solidFill") != nil:
			if c, ok := color(f.Child(NSW14, "solidFill")); ok {
				solid = &c
			}
		case f.Child(NSW14, "gradFill") != nil:
			g := f.Child(NSW14, "gradFill")
			stops := g.Child(NSW14, "gsLst").Kids()
			p.Gradient = make([]css.OfficeStop, 0, len(stops))
			for _, gs := range stops {
				if !gs.Is(NSW14, "gs") {
					continue
				}
				pos, _ := gs.AttrNS(NSW14, "pos")
				n, ok := Int(pos)
				c, okc := color(gs)
				if !ok || !okc {
					continue
				}
				p.Gradient = append(p.Gradient, css.OfficeStop{Pos: min(max(float64(n)/100000, 0), 1), Color: c})
			}
			slices.SortStableFunc(p.Gradient, func(a, b css.OfficeStop) int { return cmp.Compare(a.Pos, b.Pos) })
			p.Gradient, sampled = textShadingStops(p.Gradient)
			p.Angle = 90
			if ang, ok := g.Child(NSW14, "lin").AttrNS(NSW14, "ang"); ok {
				if n, ok := Int(ang); ok {
					p.Angle = float64(n) / 60000
				}
			}
			if len(p.Gradient) >= 2 {
				p.Gradient = rampTextStops(p.Gradient)
				set = true
			} else {
				p.Gradient = nil
			}
		}
	}
	if o := rPr.Child(NSW14, "textOutline"); o != nil && o.Child(NSW14, "noFill") == nil {
		w, _ := o.AttrNS(NSW14, "w")
		width, ok := EMU(w)
		if !ok {
			// MS-DOCX gives w no default; Word's dialog starts at 0.75 point.
			width = 0.75
		}
		if c, ok := color(o.Child(NSW14, "solidFill")); ok && width > 0 {
			p.Outline, set = &css.OfficeOutline{Color: c, Width: width}, true
		} else if g := o.Child(NSW14, "gradFill"); g != nil && width > 0 {
			// A gradient outline draws in its first stop's colour.
			for _, gs := range g.Child(NSW14, "gsLst").Kids() {
				if c, ok := color(gs); ok {
					p.Outline, set = &css.OfficeOutline{Color: c, Width: width}, true
					break
				}
			}
		}
	}
	if !set {
		return nil, solid, false
	}
	// &p would move p to the heap in every run, painted or not.
	return new(p), solid, sampled
}

// textShadingStops is [shadingStops] for the stops of a run's gradient fill.
func textShadingStops(stops []css.OfficeStop) ([]css.OfficeStop, bool) {
	if len(stops) <= typeset.MaxShadingStops {
		return stops, false
	}
	all := make([]typeset.ColorStop, len(stops))
	for i, s := range stops {
		all[i] = typeset.ColorStop{Offset: s.Pos, Color: typeset.Color{R: s.Color.R, G: s.Color.G, B: s.Color.B, A: s.Color.A}}
	}
	all, sampled := shadingStops(all)
	out := make([]css.OfficeStop, len(all))
	for i, s := range all {
		out[i] = css.OfficeStop{Pos: s.Offset, Color: css.Color{R: s.Color.R, G: s.Color.G, B: s.Color.B, A: s.Color.A}}
	}
	return out, sampled
}

// w14Color returns a w14 colour choice as the DrawingML one it mirrors,
// its alpha turned from a transparency into an opacity.
//
// # Corpus evidence
//
//   - litho/docx run-w14-effects: Word prints a glow and a shadow of
//     w14:alpha 60000 at a peak opacity of 0.4 (soft mask 102 of 255).
//   - libreoffice/docx ooxmlexport/TextEffects_Glow_Shadow_Reflection: a
//     red shadow of w14:alpha 10000 blurred 15 points peaks at 98 of 255
//     over 11 point glyphs, which an opacity of 0.1 cannot reach.
func w14Color(c *Element) *Element {
	out := &Element{Space: NSA, Local: c.Local}
	for _, a := range c.Attrs {
		a.Name.Space = ""
		out.Attrs = append(out.Attrs, a)
	}
	for _, m := range c.Kids() {
		if m.Space != NSW14 {
			continue
		}
		k := &Element{Space: NSA, Local: m.Local}
		for _, a := range m.Attrs {
			a.Name.Space = ""
			if m.Local == "alpha" && a.Name.Local == "val" {
				if v, ok := Int(a.Value); ok {
					a.Value = strconv.Itoa(100000 - min(max(v, 0), 100000))
				}
			}
			k.Attrs = append(k.Attrs, a)
		}
		out.Children = append(out.Children, k)
	}
	return out
}

// themeResolver resolves a scheme colour name in theme, phClr to ph.
func themeResolver(theme *Theme, ph *css.Color) SchemeResolver {
	return func(name string) (css.Color, bool) {
		if name == "phClr" {
			if ph == nil {
				return css.Color{}, false
			}
			return *ph, true
		}
		return theme.Color(name)
	}
}

// read reads the member e of local name local into l, colours by color
// and attributes by attr.
func (l *EffectList) read(e *Element, local string, color func(*Element) (css.Color, bool), attr func(string) (string, bool)) {
	emu := func(name string) float64 {
		v, _ := attr(name)
		f, ok := EMU(v)
		if !ok {
			return 0
		}
		return f
	}
	num := func(name string, def float64) float64 {
		v, ok := attr(name)
		if !ok {
			return def
		}
		n, ok := Int(v)
		if !ok {
			return def
		}
		return float64(n)
	}
	// ST_PositiveFixedPercentage and ST_Percentage in 1,000ths of a
	// percent, ST_PositiveFixedAngle and ST_FixedAngle in 60,000ths of a
	// degree (20.1.10.40, 20.1.10.45, 20.1.10.4, 20.1.10.23).
	pct := func(name string, def float64) float64 { return num(name, def*100000) / 100000 }
	deg := func(name string) float64 { return num(name, 0) / 60000 }
	align := func(def string) css.RectAlign {
		v, ok := attr("algn")
		if !ok {
			v = def
		}
		return rectAlign(v)
	}
	switch local {
	case "outerShdw":
		c, ok := color(e)
		if !ok {
			return
		}
		l.Effects.Shadow = &css.OfficeShadow{
			Color: c, Blur: emu("blurRad"), Dist: emu("dist"), Dir: deg("dir"),
			SX: pct("sx", 1), SY: pct("sy", 1), KX: deg("kx"), KY: deg("ky"),
			// 20.1.8.45 gives algn the default b.
			Align: align("b"),
		}
	case "glow":
		c, ok := color(e)
		if r := emu("rad"); ok && r > 0 {
			l.Effects.Glow = &css.OfficeGlow{Color: c, Radius: r}
		}
	case "reflection":
		l.Effects.Reflection = &css.OfficeReflection{
			Blur: emu("blurRad"), StartAlpha: pct("stA", 1), StartPos: pct("stPos", 0),
			EndAlpha: pct("endA", 0), EndPos: pct("endPos", 1),
			Dist: emu("dist"), Dir: deg("dir"), FadeDir: num("fadeDir", 5400000) / 60000,
			SX: pct("sx", 1), SY: pct("sy", 1), KX: deg("kx"), KY: deg("ky"),
			// 20.1.8.50 gives algn the default b.
			Align: align("b"),
		}
	case "softEdge":
		l.Effects.SoftEdge = emu("rad")
	case "innerShdw":
		c, ok := color(e)
		if !ok {
			return
		}
		l.Effects.InnerShadow = &css.OfficeShadow{Color: c, Blur: emu("blurRad"), Dist: emu("dist"), Dir: deg("dir"), SX: 1, SY: 1}
	case "prstShdw":
		// CT_PresetShadowEffect requires prst and a colour; dist and dir
		// default to 0.
		c, ok := color(e)
		name, named := attr("prst")
		if !ok || !named {
			return
		}
		l.Effects.Preset = &css.OfficePreset{Name: name, Color: c, Dist: emu("dist"), Dir: deg("dir")}
	case "blur":
		if r := emu("rad"); r > 0 {
			// 20.1.8.15 gives grow the default true.
			v, ok := attr("grow")
			l.Effects.Blur = &css.OfficeBlur{Radius: r, Grow: !ok || OnOff(v, true)}
		}
	case "fillOverlay":
		l.fillOverlay(e, color, attr)
	}
}

// fillOverlay reads a fill overlay e (20.1.8.29): its blend (20.1.10.11
// ST_BlendMode, required) and its fill, of which a solid fill whose colour
// resolves is drawn; any other is left undrawn.
func (l *EffectList) fillOverlay(e *Element, color func(*Element) (css.Color, bool), attr func(string) (string, bool)) {
	solid := e.Child(NSA, "solidFill")
	if solid == nil {
		l.undrawn("fill overlay")
		return
	}
	c, ok := color(solid)
	if !ok {
		l.undrawn("fill overlay")
		return
	}
	fo := &css.OfficeOverlay{Color: c}
	switch v, _ := attr("blend"); v {
	case "mult":
		fo.Blend = css.OfficeMultiply
	case "screen":
		fo.Blend = css.OfficeScreen
	case "darken":
		fo.Blend = css.OfficeDarken
	case "lighten":
		fo.Blend = css.OfficeLighten
	}
	l.Effects.FillOverlay = fo
}

// undrawn records the member name once.
func (l *EffectList) undrawn(name string) {
	for _, n := range l.Undrawn {
		if n == name {
			return
		}
	}
	l.Undrawn = append(l.Undrawn, name)
}

// rectAlign returns the point an ST_RectAlignment names (20.1.10.53), the
// centre for an unknown value.
func rectAlign(v string) css.RectAlign {
	a := css.RectAlign{X: 0.5, Y: 0.5}
	switch v {
	case "tl", "l", "bl":
		a.X = 0
	case "tr", "r", "br":
		a.X = 1
	}
	switch v {
	case "tl", "t", "tr":
		a.Y = 0
	case "bl", "b", "br":
		a.Y = 1
	}
	return a
}

// DrawnEffects returns the effects of the shape or the picture whose
// properties are spPr and whose style reference is style, as
// [ParseEffectList] reads them under the theme t, nil for none, and reports
// those litho does not draw.
func DrawnEffects(spPr, style *Element, t *Theme, report func(code warn.Code, effect warn.Effect, msg string)) *css.OfficeEffects {
	l := ParseEffectList(spPr, style, t)
	for _, n := range l.Undrawn {
		report(warn.ContentUnsupported, warn.Omitted, fmt.Sprintf("a drawing's %s is not drawn", n))
	}
	if p := l.Effects.Preset; p != nil {
		if _, _, ok := officefx.PresetCopies(p); !ok {
			report(warn.ContentUnsupported, warn.Omitted, "a drawing's preset shadow "+p.Name+" is not drawn")
			l.Effects.Preset = nil
		}
	}
	if l.Effects == (css.OfficeEffects{}) {
		return nil
	}
	return &l.Effects
}
