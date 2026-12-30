package docx

import (
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// relCustomXML and relCustomXMLProps are the relationship types of a
// custom XML data storage part and of its properties part (ECMA-376 Part
// 1, 15.2.4 and 15.2.5).
const (
	relCustomXML      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/customXml"
	relCustomXMLProps = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/customXmlProps"
)

// nsCustomXML is the namespace of a custom XML properties part (ECMA-376
// Part 1, 22.5).
const nsCustomXML = "http://schemas.openxmlformats.org/officeDocument/2006/customXml"

// bindings holds the custom XML data stores of a document, by item ID,
// read on the first binding.
type bindings struct {
	read  bool
	parts map[string]string
	trees map[string]*ooxml.Element
	// values holds what each binding selects, by its attributes: the controls
	// that repeat one value each name it alike.
	values map[bindingKey]boundTo
	// index holds the children of the store elements the paths step into, and
	// texts the string value of each element they select.
	index map[*ooxml.Element]*storeIndex
	texts map[*ooxml.Element]string
}

// storeIndex is the children of an element of a data store in document order,
// by what a step tests of them, each map made at the first step that asks.
type storeIndex struct {
	names, locals, attrs map[storeName][]*ooxml.Element
}

// storeName is what one test of a step asks of an element: its name, its local
// name alone, or an attribute's name and value.
type storeName struct{ space, local, value string }

// storeEntryCost is what an entry of a [storeIndex] holds: the name, its list
// and the child's slot in it.
const storeEntryCost = int64(unsafe.Sizeof(storeName{})+unsafe.Sizeof([]*ooxml.Element{}))*2 + 8

// bindingKey is the attributes of a w:dataBinding.
type bindingKey struct{ store, path, mappings string }

// boundTo is the text a binding selects, ok false for none.
type boundTo struct {
	text string
	ok   bool
}

// bindingCost is what a binding kept in [bindings.values] holds of the
// conversion's memory budget beside its text and its attributes.
const bindingCost = 192

// storeKey normalises a data store item ID: braces and case do not
// distinguish one (ECMA-376 Part 1, 22.5.2.1 itemID is a GUID).
func storeKey(id string) string {
	return strings.ToUpper(strings.Trim(strings.TrimSpace(id), "{}"))
}

// boundText returns the text the data binding of the content control
// properties pr selects (ECMA-376 Part 1, 17.5.2.6 dataBinding): the
// string value of the node its path selects in the custom XML data store
// its storeItemID names, false when the control has no binding, the store
// or the node is missing, or the path is not of the form Word writes
// ([parseBindingPath]). Word prints that value in place of the control's
// cached content when the document opens.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/customxml-two-data-stores.docx: Word
//     prints "ABC" and "HERUNTERLADEN" from two stores for two controls
//     whose cached text is "PLACEHOLDER IN DOC".
//   - litho/docx custom-xml-binding: Word prints "Northwind Traders" from
//     the store for a plain text control whose cached text is "Stale
//     cached name".
func (d *document) boundText(pr *ooxml.Element) (string, bool) {
	db := pr.Child(w, "dataBinding")
	if db == nil {
		return "", false
	}
	expr, mappings := attrOr(db, "xpath"), attrOr(db, "prefixMappings")
	if expr == "" {
		return "", false
	}
	key := bindingKey{attrOr(db, "storeItemID"), expr, mappings}
	if v, known := d.bound.values[key]; known {
		return v.text, v.ok
	}
	var v boundTo
	if path, ok := parseBindingPath(expr, prefixMap(mappings)); ok {
		if tree := d.dataStore(key.store); tree != nil {
			v.text, v.ok = d.boundValue(path, tree)
		}
	}
	if !d.take(1, bindingCost+int64(len(key.store)+len(expr)+len(mappings)), "data bindings") {
		return "", false
	}
	if d.bound.values == nil {
		d.bound.values = map[bindingKey]boundTo{}
	}
	d.bound.values[key] = v
	return v.text, v.ok
}

// dataStore returns the parsed custom XML part of the data store id, read
// under the package's limits on size and depth, nil when the document has
// none or it cannot be read.
func (d *document) dataStore(id string) *ooxml.Element {
	b := &d.bound
	if !b.read {
		b.read = true
		b.parts = map[string]string{}
		b.trees = map[string]*ooxml.Element{}
		rels, err := d.pkg.Relationships(d.ctx, d.main)
		if err != nil {
			d.stop(err)
			return nil
		}
		for _, r := range rels {
			if r.Type != relCustomXML || r.External || !d.pkg.Has(r.Target) {
				continue
			}
			props := d.pkg.RelatedPart(d.ctx, r.Target, relCustomXMLProps)
			if props == "" {
				continue
			}
			root, err := d.pkg.ParseXML(d.ctx, props, nil)
			if d.stop(err) {
				return nil
			}
			if err != nil {
				continue
			}
			if item, ok := root.AttrNS(nsCustomXML, "itemID"); ok {
				if k := storeKey(item); b.parts[k] == "" {
					b.parts[k] = r.Target
				}
			}
		}
	}
	k := storeKey(id)
	part := b.parts[k]
	if part == "" {
		return nil
	}
	if tree, ok := b.trees[k]; ok {
		return tree
	}
	tree, err := d.pkg.ParseXML(d.ctx, part, nil)
	if err != nil {
		// A store that does not parse binds nothing: the controls keep
		// their cached text, as they print it.
		d.stop(err)
		tree = nil
	}
	b.trees[k] = tree
	return tree
}

// prefixMap reads the prefix mappings of a data binding (ECMA-376 Part
// 1, 17.5.2.6 prefixMappings): space-separated xmlns:prefix='uri'
// declarations, quoted with ' or ".
func prefixMap(s string) map[string]string {
	ns := map[string]string{}
	for s != "" {
		i := strings.Index(s, "xmlns:")
		if i < 0 {
			break
		}
		s = s[i+len("xmlns:"):]
		eq := strings.IndexByte(s, '=')
		if eq <= 0 || eq+1 >= len(s) {
			break
		}
		prefix, q := strings.TrimSpace(s[:eq]), s[eq+1]
		if q != '\'' && q != '"' {
			break
		}
		end := strings.IndexByte(s[eq+2:], q)
		if end < 0 {
			break
		}
		ns[prefix] = s[eq+2 : eq+2+end]
		s = s[eq+2+end+1:]
	}
	return ns
}

// bindingStep is one step of a binding path: an element, or as the last
// step an attribute, by namespace and local name (any element for a
// wildcard), the conditions its predicates set, and the 1-based position
// among the siblings that match all of them an element step names, 0 for
// the first.
type bindingStep struct {
	space, local string
	any, attr    bool
	conds        []bindingCond
	index        int
}

// bindingCond is one condition of a predicate: the element's local name
// is local (name() and local-name()), or its attribute space:local holds
// value (@name='value').
type bindingCond struct {
	attr         bool
	space, local string
	value        string
}

// bindingPath is a parsed binding path ([parseBindingPath]).
type bindingPath []bindingStep

// parseBindingPath reads expr as the location paths Word and the
// template tools that fill its stores write for a data binding (ECMA-376
// Part 1, 17.5.2.6 xpath): an absolute path of child steps, each a
// qualified name or *, its predicates a positive integer or conditions
// joined by "and" (name()='p:n', local-name()='n', @p:a='v'), the last
// step possibly an attribute step:
//
//	/ns0:root[1]/ns0:customer[1]/ns0:name[1]
//	/ns0:root[1]/ns0:customer[1]/@id
//	/*[name()='f:fields']/*[name()='f:field' and @ref='subject']/@text
//
// A step's prefix resolves through ns; a name without one is in no
// namespace, as XPath 1.0, 2.3 reads it. name() compares the local part
// alone: the store's tree keeps no prefixes, and a template names an
// element by the prefix its store declares, which may bind another URI
// than the mappings'. false for any other expression and for an unknown
// prefix: such a binding keeps the control's cached text. Each step tests each
// child of the node before it once, so a walk costs at most the store's size.
func parseBindingPath(expr string, ns map[string]string) (bindingPath, bool) {
	var path bindingPath
	s := strings.TrimSpace(expr)
	for s != "" {
		if s[0] != '/' || len(path) > 0 && path[len(path)-1].attr {
			return nil, false
		}
		s = s[1:]
		var st bindingStep
		if strings.HasPrefix(s, "@") {
			st.attr = true
			s = s[1:]
		}
		if !st.attr && strings.HasPrefix(s, "*") {
			st.any = true
			s = s[1:]
		} else {
			space, local, rest, ok := resolveName(s, ns)
			if !ok {
				return nil, false
			}
			st.space, st.local, s = space, local, rest
		}
		for strings.HasPrefix(s, "[") {
			if st.attr {
				return nil, false
			}
			end := strings.IndexByte(s, ']')
			if end < 0 {
				return nil, false
			}
			if !st.predicate(s[1:end], ns) {
				return nil, false
			}
			s = s[end+1:]
		}
		path = append(path, st)
	}
	return path, len(path) > 0
}

// maxPositionDigits is the most digits of a positional predicate: a longer
// one is no path litho reads. Anti-DoS guard, not spec-mandated: it keeps the
// position within a 32-bit int, far past the children of a real data store.
const maxPositionDigits = 8

// predicate reads the content of one predicate of the step st: a
// positive integer, its position, or conditions joined by "and".
func (st *bindingStep) predicate(p string, ns map[string]string) bool {
	p = strings.TrimSpace(p)
	if p != "" && p[0] >= '0' && p[0] <= '9' {
		if st.index != 0 || len(p) > maxPositionDigits {
			return false
		}
		n := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
			n = n*10 + int(c-'0')
		}
		st.index = n
		return n >= 1
	}
	for part := range strings.SplitSeq(p, " and ") {
		lhs, lit, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return false
		}
		value, ok := literal(strings.TrimSpace(lit))
		if !ok {
			return false
		}
		switch lhs = strings.TrimSpace(lhs); {
		case lhs == "name()" || lhs == "local-name()":
			_, local, _ := strings.Cut(value, ":")
			if !strings.Contains(value, ":") {
				local = value
			}
			if !isNCName(local) || lhs == "local-name()" && local != value {
				return false
			}
			st.conds = append(st.conds, bindingCond{local: local})
		case strings.HasPrefix(lhs, "@"):
			space, local, rest, ok := resolveName(lhs[1:], ns)
			if !ok || rest != "" {
				return false
			}
			st.conds = append(st.conds, bindingCond{attr: true, space: space, local: local, value: value})
		default:
			return false
		}
	}
	return true
}

// literal returns the string an XPath literal quoted with ' or " holds.
func literal(s string) (string, bool) {
	if len(s) < 2 || s[0] != s[len(s)-1] || s[0] != '\'' && s[0] != '"' || strings.IndexByte(s[1:len(s)-1], s[0]) >= 0 {
		return "", false
	}
	return s[1 : len(s)-1], true
}

// resolveName reads the qualified name at the start of s and returns its
// namespace, through ns, its local part and what follows it.
func resolveName(s string, ns map[string]string) (space, local, rest string, ok bool) {
	n := qnameLen(s)
	if n == 0 {
		return "", "", "", false
	}
	qn := s[:n]
	if prefix, l, found := strings.Cut(qn, ":"); found {
		uri, known := ns[prefix]
		if !known {
			return "", "", "", false
		}
		return uri, l, s[n:], true
	}
	return "", qn, s[n:], true
}

// qnameLen returns the length of the qualified name at the start of s: a
// name, or two joined by one colon; 0 for none.
func qnameLen(s string) int {
	n, colon, start := 0, false, true
	for n < len(s) {
		r, size := utf8.DecodeRuneInString(s[n:])
		switch {
		case r == ':' && !colon && !start:
			colon, start = true, true
		case unicode.IsLetter(r) || r == '_' || !start && (unicode.IsDigit(r) || r == '-' || r == '.'):
			start = false
		default:
			return nameEnd(n, start)
		}
		n += size
	}
	return nameEnd(n, start)
}

// nameEnd returns n, or 0 when the name ends where a part should start:
// on a colon, or before any character.
func nameEnd(n int, start bool) int {
	if start {
		return 0
	}
	return n
}

// isNCName reports a name without a colon that starts as a name does.
func isNCName(s string) bool {
	return s != "" && !strings.Contains(s, ":") && qnameLen(s) == len(s)
}

// matches reports whether the element e passes the step st's test and
// conditions.
func (st *bindingStep) matches(e *ooxml.Element) bool {
	if !st.any && (e.Space != st.space || e.Local != st.local) {
		return false
	}
	for _, c := range st.conds {
		if !c.attr {
			if e.Local != c.local {
				return false
			}
			continue
		}
		if v, ok := e.AttrNS(c.space, c.local); !ok || v != c.value {
			return false
		}
	}
	return true
}

// bindingCheckEvery is how many store nodes are visited between two checks of
// the context: each control may walk a whole store.
const bindingCheckEvery = 4096

// boundValue walks the path p from root, the store's document element, and
// returns the string value of the node it selects: an attribute's value,
// or an element's text and its descendants' in document order.
// false when no node matches a step, or once the conversion has failed.
func (d *document) boundValue(p bindingPath, root *ooxml.Element) (string, bool) {
	if root == nil || len(p) == 0 {
		return "", false
	}
	last := &ooxml.Element{Children: []*ooxml.Element{root}}
	for _, st := range p {
		if st.attr {
			if v, ok := last.AttrNS(st.space, st.local); ok {
				return v, true
			}
			return "", false
		}
		pick := d.storeChild(last, &st)
		if pick == nil {
			return "", false
		}
		last = pick
	}
	if text, known := d.bound.texts[last]; known {
		return text, true
	}
	var b strings.Builder
	d.gatherText(last, &b, 0)
	text := strings.ToValidUTF8(b.String(), "")
	if d.bound.texts == nil {
		d.bound.texts = map[*ooxml.Element]string{}
	}
	d.bound.texts[last] = text
	return text, true
}

// fewChildren is how many children of a store element a step reads through
// rather than index.
const fewChildren = 16

// storeChild returns the child of the store element e the step st selects,
// nil for none.
func (d *document) storeChild(e *ooxml.Element, st *bindingStep) *ooxml.Element {
	kids, exact := e.Children, false
	if len(kids) > fewChildren {
		kids, exact = d.storeKids(e, st)
	}
	n := max(st.index, 1)
	if exact {
		if n > len(kids) {
			return nil
		}
		return kids[n-1]
	}
	for _, k := range kids {
		if !d.visitStore() {
			return nil
		}
		if !st.matches(k) {
			continue
		}
		if n--; n == 0 {
			return k
		}
	}
	return nil
}

// storeKids returns the children of e that pass the test of st the fewest
// pass, exact when it is the only one.
func (d *document) storeKids(e *ooxml.Element, st *bindingStep) (kids []*ooxml.Element, exact bool) {
	ix := d.bound.index[e]
	if ix == nil {
		if d.bound.index == nil {
			d.bound.index = map[*ooxml.Element]*storeIndex{}
		}
		ix = &storeIndex{}
		d.bound.index[e] = ix
	}
	kids, tests := e.Children, 0
	narrow := func(m *map[storeName][]*ooxml.Element, name storeName, names func(k *ooxml.Element, add func(storeName))) {
		if *m == nil {
			*m = map[storeName][]*ooxml.Element{}
			for _, k := range e.Children {
				names(k, func(n storeName) {
					if d.visitStore() && d.take(1, storeEntryCost, "data bindings") {
						(*m)[n] = append((*m)[n], k)
					}
				})
			}
		}
		tests++
		if found := (*m)[name]; len(found) < len(kids) {
			kids = found
		}
	}
	if !st.any {
		narrow(&ix.names, storeName{space: st.space, local: st.local}, func(k *ooxml.Element, add func(storeName)) {
			add(storeName{space: k.Space, local: k.Local})
		})
	}
	for _, c := range st.conds {
		if !c.attr {
			narrow(&ix.locals, storeName{local: c.local}, func(k *ooxml.Element, add func(storeName)) {
				add(storeName{local: k.Local})
			})
			continue
		}
		narrow(&ix.attrs, storeName{space: c.space, local: c.local, value: c.value}, func(k *ooxml.Element, add func(storeName)) {
			for _, a := range k.Attrs {
				add(storeName{space: a.Name.Space, local: a.Name.Local, value: a.Value})
			}
		})
	}
	return kids, tests <= 1
}

// visitStore counts a visited node of a data store and reports whether the
// walk goes on: it ends with the context and with the conversion.
func (d *document) visitStore() bool {
	d.storeVisits++
	if d.storeVisits%bindingCheckEvery == 0 {
		d.stop(d.ctx.Err())
	}
	return d.err == nil
}

// gatherText appends the text of e and of its descendants to b, in
// document order, charged as [document.take] does.
func (d *document) gatherText(e *ooxml.Element, b *strings.Builder, depth int) {
	if depth > maxNesting || !d.visitStore() {
		return
	}
	if len(e.Children) == 0 {
		if d.take(len(e.Text), 1, "bound text") {
			b.WriteString(e.Text)
		}
		return
	}
	for _, k := range e.Children {
		d.gatherText(k, b, depth+1)
	}
}

// boundContent returns the content a content control whose properties
// are pr shows in place of its cached content when its data binding
// selects a value ([document.boundText]): one run of that text, in the
// run properties of the cached content's first run, without the
// placeholder's character style when the control shows its placeholder
// (17.5.2.39 showingPlcHdr). A drop-down list or a combo box shows the
// display text of the item whose value the store holds. A plain text
// control, one of no kind, a drop-down list and a combo box take their
// data. A date, a check box, a picture, a rich text control, a building block
// gallery, a group, a citation, a bibliography and an equation keep their
// cached content, which Word formats when it stores the value. nil keeps the
// cached content.
func (d *document) boundContent(pr, content *ooxml.Element) *ooxml.Element {
	if pr == nil {
		return nil
	}
	for _, k := range []string{"date", "picture", "docPartObj", "docPartList", "group", "citation", "bibliography", "equation", "richText"} {
		if pr.Child(w, k) != nil {
			return nil
		}
	}
	if pr.Child(ooxml.NSW14, "checkbox") != nil {
		return nil
	}
	text, ok := d.boundText(pr)
	if !ok {
		return nil
	}
	for _, k := range []string{"dropDownList", "comboBox"} {
		for _, it := range pr.Child(w, k).Kids() {
			if it.Is(w, "listItem") && attrOr(it, "value") == text {
				if disp, ok := it.Attr("displayText"); ok {
					text = disp
				}
				break
			}
		}
	}
	run := &ooxml.Element{Space: w, Local: "r"}
	if rpr := firstRunProps(content); rpr != nil {
		if pr.Child(w, "showingPlcHdr") != nil {
			rpr = withoutChild(rpr, "rStyle")
		}
		run.Children = append(run.Children, rpr)
	}
	run.Children = append(run.Children, &ooxml.Element{Space: w, Local: "t", Text: text})
	return &ooxml.Element{Space: w, Local: "sdtContent", Children: []*ooxml.Element{run}}
}

// firstRunProps returns the run properties of the first run under e, nil
// for none.
func firstRunProps(e *ooxml.Element) *ooxml.Element {
	var found *ooxml.Element
	var walk func(e *ooxml.Element, depth int) bool
	walk = func(e *ooxml.Element, depth int) bool {
		if e == nil || depth > maxNesting {
			return false
		}
		if e.Is(w, "r") {
			found = e.Child(w, "rPr")
			return true
		}
		for _, k := range e.Kids() {
			if walk(k, depth+1) {
				return true
			}
		}
		return false
	}
	walk(e, 0)
	return found
}

// withoutChild returns a copy of e without its children named local.
func withoutChild(e *ooxml.Element, local string) *ooxml.Element {
	c := *e
	c.Children = nil
	for _, k := range e.Children {
		if !k.Is(w, local) {
			c.Children = append(c.Children, k)
		}
	}
	return &c
}
