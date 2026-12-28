package rtf

import (
	"encoding/xml"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// math is an equation being read (RTF 1.9.1, Mathematics): its groups are
// the elements of Office math (ECMA-376 Part 1, 22.1) under their names
// after an "m".
type math struct {
	open []*ooxml.Element
	// run is the text of the m:r open, prop the property whose value is
	// read, and text what either has so far, which [math.end] gives it.
	run, prop *ooxml.Element
	text      []byte
}

// end ends the run or the property being read.
func (m *math) end() {
	if m.run != nil {
		m.run.Text = string(m.text)
	}
	if m.prop != nil {
		m.prop.Attrs = []xml.Attr{attr("val", string(m.text))}
	}
	m.run, m.prop, m.text = nil, nil, m.text[:0]
}

// mathArgs are the elements of Office math that hold runs (ECMA-376 Part 1,
// 22.1.2: CT_OMath and CT_OMathArg).
var mathArgs = map[string]bool{
	"oMath": true, "e": true, "num": true, "den": true, "sub": true, "sup": true, "deg": true, "lim": true, "fName": true,
}

// mathDest opens the element of a math group.
func (r *reader) mathDest(w string) bool {
	g := r.group()
	switch w {
	case "mmath":
		return g.dest == inBody
	case "mmathPict":
		r.skip()
		return true
	case "mctrlPr":
		r.skip()
		return true
	}
	e := r.ns(ooxml.NSM, w[1:])
	outer := r.math
	if g.dest != inMath {
		if g.dest != inBody {
			r.skip()
			return true
		}
		g.dest = inMath
		r.math = &math{}
		r.onClose(func() {
			r.math = outer
			r.addPara(e)
		})
	} else {
		parent := outer.open[len(outer.open)-1]
		parent.Children = append(parent.Children, e)
	}
	m := r.math
	m.end()
	m.open = append(m.open, e)
	r.onClose(func() {
		m.end()
		m.open = m.open[:len(m.open)-1]
	})
	return true
}

// mathText adds text to the run open, or as the value of a property.
func (r *reader) mathText(s string) {
	m := r.math
	if m == nil || len(m.open) == 0 {
		return
	}
	e := m.open[len(m.open)-1]
	switch {
	case e.Local == "r":
		if m.run == nil {
			if len(e.Children) == 0 {
				// Without a style of its own the run is text.
				e.Children = append(e.Children, r.ns(ooxml.NSM, "rPr", r.ns(ooxml.NSM, "nor")))
			}
			if pr := r.runPr(&r.group().char); pr != nil {
				e.Children = append(e.Children, pr)
			}
			m.run = r.ns(ooxml.NSM, "t")
			m.run.Attrs = preserve
			e.Children = append(e.Children, m.run)
		}
	case len(m.open) > 1 && strings.HasSuffix(m.open[len(m.open)-2].Local, "Pr"):
		m.prop = e
	case strings.HasSuffix(e.Local, "Pr") || strings.TrimSpace(s) == "":
		return
	default:
		// Text in no run, which the source left out, is one of the argument
		// around it.
		i := len(m.open) - 1
		for i >= 0 && !mathArgs[m.open[i].Local] {
			i--
		}
		if i < 0 {
			r.addText(s)
			return
		}
		if m.run == nil {
			m.run = r.ns(ooxml.NSM, "t")
			m.run.Attrs = preserve
			m.open[i].Children = append(m.open[i].Children, r.ns(ooxml.NSM, "r", m.run))
		}
	}
	r.fail(r.story.charge.text.Add(len(s)))
	m.text = append(m.text, s...)
}

// mathWord reads a control word of a math run, a property with a number.
func (r *reader) mathWord(w string, v int) bool {
	m := r.math
	if m == nil || len(m.open) == 0 || m.open[len(m.open)-1].Local != "r" {
		return false
	}
	var name, value string
	switch w {
	case "msty":
		name, value = "sty", [...]string{"p", "b", "i", "bi"}[max(0, min(v, 3))]
	case "mscr":
		name, value = "scr", [...]string{"roman", "script", "fraktur", "double-struck", "sans-serif", "monospace"}[max(0, min(v, 5))]
	case "mnor", "mlit":
		name, value = w[1:], "1"
	default:
		return false
	}
	run := m.open[len(m.open)-1]
	if len(run.Children) == 0 || !run.Children[0].Is(ooxml.NSM, "rPr") {
		run.Children = append([]*ooxml.Element{r.ns(ooxml.NSM, "rPr")}, run.Children...)
	}
	run.Children[0].Children = append(run.Children[0].Children, setAttrs(r.ns(ooxml.NSM, name), "val", value))
	return true
}
