package odf

import (
	"encoding/xml"
	"slices"
	"strconv"
	"strings"
)

// chainBlock is how many ancestors of a style [Styles.Chain] folds into one.
// A chain of fewer than two blocks, as every document an application wrote
// holds, is never folded.
const chainBlock = 32

// foldedStyle stands for a style and all its ancestors but the farthest.
type foldedStyle struct{ root, style *Style }

// Chain returns the style family:name and its ancestors, the farthest first,
// as scope sees them (ODF 1.3, Part 3, 16.2: an automatic style's parent is a
// common style). A cycle stops where it repeats.
//
// The ancestors of a long chain come folded into one style that sets what
// they set together ([Styles.fold]), kept for the other styles that inherit
// from them, so a chain costs its length once, however many styles end it. The
// style itself is never folded.
func (s *Styles) Chain(scope Scope, family, name string) []*Style {
	var chain []*Style
	// seen holds the styles of a chain past chainBlock; a shorter one is
	// searched.
	var seen map[*Style]bool
	var above foldedStyle
	for st := s.Style(scope, family, name); st != nil; st = s.parent(scope, family, st) {
		if f, ok := s.folded[st]; ok && len(chain) > 0 {
			above = f
			break
		}
		if seen[st] || seen == nil && slices.Contains(chain, st) {
			break
		}
		chain = append(chain, st)
		if seen == nil && len(chain) > chainBlock {
			seen = map[*Style]bool{}
			for _, c := range chain {
				seen[c] = true
			}
		} else if seen != nil {
			seen[st] = true
		}
	}
	slices.Reverse(chain)
	if above.root == nil {
		if len(chain) <= 2*chainBlock {
			return chain
		}
		above, chain = foldedStyle{root: chain[0], style: &Style{Family: family, Auto: true, El: &Element{}}}, chain[1:]
	}
	for len(chain) >= 2*chainBlock {
		last := chain[chainBlock-1]
		above.style = s.fold(append([]*Style{above.style}, chain[:chainBlock]...))
		if s.folded == nil {
			s.folded = map[*Style]foldedStyle{}
		}
		s.folded[last] = above
		chain = chain[chainBlock:]
	}
	return append([]*Style{above.root, above.style}, chain...)
}

// parent returns the style st inherits from as scope sees it, nil for none.
func (s *Styles) parent(scope Scope, family string, st *Style) *Style {
	if st.Parent == "" {
		return nil
	}
	if p := s.common[styleKey(family, st.Parent)]; p != nil || !st.Auto {
		return p
	}
	return s.Style(scope, family, st.Parent)
}

// foldedAttrCost and foldedStyleCost are what an attribute or a child of a
// folded style and the style itself take, charged against the memory budget.
const (
	foldedAttrCost  = 64
	foldedStyleCost = 512
)

// fold returns one style that sets what styles, each inheriting from the one
// before it, set together: the nearest value of each attribute, and the
// children of each property element.
func (s *Styles) fold(styles []*Style) *Style {
	near := styles[len(styles)-1]
	out := &Style{Name: near.Name, DisplayName: near.DisplayName, Family: near.Family, Parent: styles[0].Name, Next: near.Next, Class: near.Class, Auto: true}
	el := &Element{Name: near.El.Name}
	// props are the property elements of el by name.
	props := map[xml.Name]*foldedProps{}
	own := &foldedProps{el: el, attrs: map[xml.Name]int{}}
	for _, st := range styles {
		out.Auto = out.Auto && st.Auto
		if st.ListStyle != "" {
			out.ListStyle = st.ListStyle
		}
		if st.HasMasterPage {
			out.MasterPage, out.HasMasterPage = st.MasterPage, true
		}
		if st.OutlineLevel > 0 {
			out.OutlineLevel = st.OutlineLevel
		}
		own.lay(st.El.Attr, false)
		for _, c := range st.El.Children {
			if c.IsText() || !strings.HasSuffix(c.Name.Local, "-properties") {
				continue
			}
			p := props[c.Name]
			if p == nil {
				p = &foldedProps{el: &Element{Name: c.Name}, attrs: map[xml.Name]int{}, kids: map[xml.Name]int{}}
				props[c.Name] = p
				el.Children = append(el.Children, p.el)
			}
			p.lay(c.Attr, s.Percentages && !st.Auto)
			for _, k := range c.Children {
				if k.IsText() {
					continue
				}
				if i, ok := p.kids[k.Name]; ok {
					p.el.Children[i] = k
					continue
				}
				p.kids[k.Name] = len(p.el.Children)
				p.el.Children = append(p.el.Children, k)
			}
		}
	}
	n := len(el.Attr)
	for _, c := range el.Children {
		c.Attr = slices.DeleteFunc(c.Attr, func(a xml.Attr) bool { return a.Name.Local == "" })
		n += len(c.Attr) + len(c.Children)
	}
	s.mem.Take(1, foldedStyleCost, "styles")
	s.mem.Take(int64(n), foldedAttrCost, "styles")
	out.El = el
	return out
}

// foldedProps is a property element being folded, with the place in it of
// each attribute and of each child.
type foldedProps struct {
	el          *Element
	attrs, kids map[xml.Name]int
}

// lay sets attrs over those of p. A percentage of a size or a margin is
// worked out against the value below it when percentages is set, and leaves
// that value otherwise.
func (p *foldedProps) lay(attrs []xml.Attr, percentages bool) {
	for _, a := range attrs {
		for _, k := range replacedProps(a) {
			if i, ok := p.attrs[k]; ok {
				p.el.Attr[i].Name = xml.Name{}
				delete(p.attrs, k)
			}
		}
	}
	for _, a := range attrs {
		i, ok := p.attrs[a.Name]
		if !ok {
			p.attrs[a.Name] = len(p.el.Attr)
			p.el.Attr = append(p.el.Attr, a)
			continue
		}
		if pc, isPercent := Percent(a.Value); isPercent && percentOfParent(a.Name) {
			if !percentages || pc <= 0 {
				continue
			}
			below := p.el.Attr[i].Value
			if l, ok := Length(below); ok {
				a.Value = strconv.FormatFloat(l*pc, 'g', -1, 64) + "pt"
			} else if q, ok := Percent(below); ok {
				a.Value = strconv.FormatFloat(q*pc*100, 'g', -1, 64) + "%"
			}
		}
		p.el.Attr[i].Value = a.Value
	}
}

// percentOfParent reports the properties whose percentage is one of the value
// the parent style gives them (ODF 1.3, Part 3, 20.190 fo:font-size and
// 20.200 to 20.205, the margins and the indent).
func percentOfParent(n xml.Name) bool {
	return strings.HasPrefix(n.Local, "font-size") || strings.HasPrefix(n.Local, "margin") || n.Local == "text-indent"
}

// boxSides are the suffixes of the properties of one side of a box.
var boxSides = []string{"-top", "-bottom", "-left", "-right"}

// replacedProps returns the other properties that a, set nearer, replaces: a
// property of the four sides of a box those of each side, a font's name its
// family and the reverse, a line's style its type, a line height the other
// kinds of it, and a color the automatic one and the reverse.
func replacedProps(a xml.Attr) []xml.Name {
	var out []xml.Name
	add := func(space string, locals ...string) {
		for _, l := range locals {
			out = append(out, xml.Name{Space: space, Local: l})
		}
	}
	local := a.Name.Local
	switch local {
	case "margin", "padding", "border", "border-line-width":
		for _, side := range boxSides {
			add(a.Name.Space, local+side)
		}
	case "font-name", "font-name-asian", "font-name-complex":
		suffix := strings.TrimPrefix(local, "font-name")
		add(NSFO, "font-family"+suffix)
		add(NSStyle, "font-family"+suffix, "font-family-generic"+suffix, "font-pitch"+suffix)
	case "font-family", "font-family-asian", "font-family-complex":
		suffix := strings.TrimPrefix(local, "font-family")
		add(NSStyle, "font-name"+suffix, "font-family-generic"+suffix, "font-pitch"+suffix)
	case "text-underline-style", "text-overline-style", "text-line-through-style":
		add(NSStyle, strings.TrimSuffix(local, "style")+"type")
	case "line-height", "line-height-at-least", "line-spacing":
		add(NSFO, "line-height")
		add(NSStyle, "line-height-at-least", "line-spacing")
		out = slices.DeleteFunc(out, func(n xml.Name) bool { return n == a.Name })
	case "color":
		add(NSStyle, "use-window-font-color")
	case "use-window-font-color":
		if a.Value == "true" {
			add(NSFO, "color")
		}
	}
	return out
}
