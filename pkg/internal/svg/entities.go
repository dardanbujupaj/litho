package svg

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"strconv"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// ErrEntityNesting reports a reference to an internal entity whose
// expansion sets off more references than a browser expands: a deep
// nesting, or an entity that refers to itself, directly or in a ring.
var ErrEntityNesting = errors.New("svg: entity references nest past the limit")

// maxEntityExpansions caps the non-empty entity expansions one reference
// in content sets off, its own included: past it the drawing is refused
// with [ErrEntityNesting]. It is the bound Chromium sets: its XML parser
// fails the document past ten, which also stops an entity that refers to
// itself, directly or in a ring (XML 1.0, 4.1, WFC: No Recursion).
// Anti-DoS guard, not spec-mandated: real files nest one or two.
//
// # Corpus evidence
//
//   - probe, svg: Chromium in gotenberg/gotenberg:9.10.3 shows, as an img
//     and as a page, a reference to an entity of two references to one of
//     two (seven expansions), and refuses with "Entity too big" a
//     reference to an entity of ten references (eleven), a self-reference
//     and a ring of two.
const maxEntityExpansions = 10

// entityCost is what one entity declaration of an internal DTD subset costs
// the conversion's memory budget while the entities are expanded, its name
// and its value aside: its entry in the table of names, which it takes even
// when the name was declared before it.
const entityCost = 128

// predefinedEntities are the five entities every XML processor knows
// (XML 1.0, 4.6): a declaration does not replace them, and a reference to
// one is left to the HTML parser, which reads them alike.
var predefinedEntities = map[string]bool{"lt": true, "gt": true, "amp": true, "apos": true, "quot": true}

// expandEntities returns data with the DOCTYPE of its prolog dropped and
// each reference to an internal general entity its internal DTD subset
// declares replaced, as Chromium shows the file (XML 1.0, 4.4): in
// content by the replacement text read again as content, its own
// references expanded, at most [maxEntityExpansions] for one reference;
// in an attribute value by the replacement text as it stands, a reference
// it holds kept as text, as Chromium keeps it (XML's normalization of
// attribute values, 3.3.3, would expand it). The replacement text of an
// entity is its literal value with character references decoded (4.5).
// References in comments, processing instructions, CDATA sections and
// tags outside attribute values stay. Character references, the five
// predefined entities and undeclared names are left to the HTML parser,
// which reads the first two as XML does and HTML's named references among
// the last.
//
// Parameter entities of the subset are read as declarations where they
// are referenced; external entities, parameter or general, expand to
// nothing and are never fetched; the first declaration of a name holds
// (4.2). ELEMENT, ATTLIST and NOTATION declarations are skipped: default
// attribute values are not applied.
//
// data is returned as it is when its prolog holds no DOCTYPE with an
// internal subset, and when the subset does not read as XML: the HTML
// parser then reads the file as it stands. ctx's budget is charged the
// declarations, the text read, the document's and each replacement text
// expanded, and each reference, which bounds the time expansions take, and
// the text written, before the result's memory is taken. held is what it
// still holds for the result, for the caller to release once it drops it.
// [ErrEntityNesting] reports a nesting past the cap; ctx's error stops the
// expansion.
func expandEntities(ctx context.Context, data []byte) (out []byte, held int64, err error) {
	start, open, ok := doctypeStart(data)
	if !ok {
		return data, 0, nil
	}
	mem := limits.BudgetFrom(ctx)
	t := &entityTable{values: map[string][]byte{}, mem: mem}
	defer func() { mem.Release(t.held - held) }()
	end, ok, err := t.subset(data, open, 0)
	if err != nil {
		return nil, 0, err
	}
	if !ok {
		return data, 0, nil
	}
	body := data[end:]
	// The first pass measures, the second writes into a buffer of the
	// measured size: a refused expansion takes no memory.
	count := &expander{ctx: ctx, t: t, written: start, due: start}
	if err := cmp.Or(count.content(body, 0), count.settle()); err != nil {
		return nil, 0, err
	}
	w := &expander{ctx: ctx, t: t, out: make([]byte, 0, count.written), write: true}
	w.emit(data[:start])
	if err := w.content(body, 0); err != nil {
		return nil, 0, err
	}
	return w.out, int64(count.written), nil
}

// doctypeStart finds the DOCTYPE of data's prolog (XML 1.0, 2.8), past a
// byte order mark, the XML declaration, comments, processing instructions
// and white space. It returns where the DOCTYPE starts and where its
// internal subset opens, after the [; false when the prolog holds no
// DOCTYPE or one without an internal subset.
func doctypeStart(data []byte) (int, int, bool) {
	i := 0
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) {
		i = 3
	}
	for {
		i = skipSpace(data, i)
		rest := data[i:]
		switch {
		case bytes.HasPrefix(rest, []byte("<!--")):
			end := bytes.Index(rest[4:], []byte("-->"))
			if end < 0 {
				return 0, 0, false
			}
			i += 4 + end + 3
		case bytes.HasPrefix(rest, []byte("<?")):
			end := bytes.Index(rest, []byte("?>"))
			if end < 0 {
				return 0, 0, false
			}
			i += end + 2
		case bytes.HasPrefix(rest, []byte("<!DOCTYPE")):
			// doctypedecl ::= '<!DOCTYPE' S Name (S ExternalID)? S? ('['
			// intSubset ']' S?)? '>': the name and the external
			// identifier hold no [ or > outside their quoted literals.
			for j := i + len("<!DOCTYPE"); j < len(data); j++ {
				switch data[j] {
				case '"', '\'':
					end := bytes.IndexByte(data[j+1:], data[j])
					if end < 0 {
						return 0, 0, false
					}
					j += 1 + end
				case '[':
					return i, j + 1, true
				case '>':
					return 0, 0, false
				}
			}
			return 0, 0, false
		default:
			return 0, 0, false
		}
	}
}

// entityTable holds the entities an internal DTD subset declares, the
// general ones by name and the parameter ones by their name after a %,
// each by its replacement text; an external entity's is empty.
type entityTable struct {
	values map[string][]byte
	// mem is the conversion's budget, nil for none, and held what it was
	// charged for the entities.
	mem  *limits.Budget
	held int64
}

// hold charges n bytes read, written or kept.
func (t *entityTable) hold(n int) error {
	if err := t.mem.Charge(int64(n), "the entities of an SVG drawing"); err != nil {
		return err
	}
	t.held += int64(n)
	return nil
}

// subset reads the declarations of s from i: an internal subset when
// depth is 0, up to its ]>, else the replacement text of a parameter
// entity, whole (XML 1.0, 2.8, intSubset). It returns where it ends;
// false when s does not read as XML; an error past the nesting a browser
// expands or the budget.
func (t *entityTable) subset(s []byte, i, depth int) (int, bool, error) {
	for {
		i = skipSpace(s, i)
		rest := s[i:]
		switch {
		case len(rest) == 0:
			return i, depth > 0, nil
		case rest[0] == ']' && depth == 0:
			i = skipSpace(s, i+1)
			if i >= len(s) || s[i] != '>' {
				return 0, false, nil
			}
			return i + 1, true, nil
		case bytes.HasPrefix(rest, []byte("<!--")):
			end := bytes.Index(rest[4:], []byte("-->"))
			if end < 0 {
				return 0, false, nil
			}
			i += 4 + end + 3
		case bytes.HasPrefix(rest, []byte("<?")):
			end := bytes.Index(rest, []byte("?>"))
			if end < 0 {
				return 0, false, nil
			}
			i += end + 2
		case bytes.HasPrefix(rest, []byte("<!ENTITY")):
			n, ok, err := t.declaration(s, i+len("<!ENTITY"))
			if !ok || err != nil {
				return 0, false, err
			}
			i = n
		case bytes.HasPrefix(rest, []byte("<!")):
			// An ELEMENT, ATTLIST or NOTATION declaration, whose quoted
			// literals may hold a >.
			n, ok := skipMarkup(s, i+2)
			if !ok {
				return 0, false, nil
			}
			i = n
		case rest[0] == '%':
			// A parameter-entity reference between declarations (2.8,
			// DeclSep) reads its replacement text as declarations, as
			// Chromium does; an external one reads as nothing.
			name, n, ok := refName(s, i+1)
			if !ok {
				return 0, false, nil
			}
			v, declared := t.values["%"+string(name)]
			if !declared {
				return 0, false, nil
			}
			if len(v) > 0 {
				if depth >= maxEntityExpansions {
					return 0, false, ErrEntityNesting
				}
				if err := t.hold(len(v)); err != nil {
					return 0, false, err
				}
				if _, ok, err := t.subset(v, 0, depth+1); !ok || err != nil {
					return 0, false, err
				}
			}
			i = n
		default:
			return 0, false, nil
		}
	}
}

// declaration reads an entity declaration of s from i, after its
// <!ENTITY (XML 1.0, 4.2): a general or a parameter entity, internal by
// its literal value or external by its identifiers. It returns where the
// declaration ends; false when it does not read as XML; the budget's error.
func (t *entityTable) declaration(s []byte, i int) (int, bool, error) {
	j := skipSpace(s, i)
	if j == i {
		return 0, false, nil
	}
	key := ""
	if j < len(s) && s[j] == '%' {
		k := skipSpace(s, j+1)
		if k == j+1 {
			return 0, false, nil
		}
		key, j = "%", k
	}
	name, j, ok := xmlName(s, j)
	if !ok {
		return 0, false, nil
	}
	key += name
	k := skipSpace(s, j)
	if k == j || k >= len(s) {
		return 0, false, nil
	}
	switch {
	case s[k] == '"' || s[k] == '\'':
		end := bytes.IndexByte(s[k+1:], s[k])
		if end < 0 {
			return 0, false, nil
		}
		value, ok := replacementText(s[k+1 : k+1+end])
		if !ok {
			return 0, false, nil
		}
		k = skipSpace(s, k+1+end+1)
		if k >= len(s) || s[k] != '>' {
			return 0, false, nil
		}
		return t.declare(key, value, k+1)
	case bytes.HasPrefix(s[k:], []byte("SYSTEM")), bytes.HasPrefix(s[k:], []byte("PUBLIC")):
		// An external entity (4.2.2) is never read: its replacement text
		// is empty, as Chromium has it. Its identifiers and an NDATA
		// name run to the >.
		n, ok := skipMarkup(s, k)
		if !ok {
			return 0, false, nil
		}
		return t.declare(key, nil, n)
	}
	return 0, false, nil
}

// declare records the entity key with its replacement text unless a
// declaration of it came first (XML 1.0, 4.2) or it is predefined (4.6),
// and returns end.
func (t *entityTable) declare(key string, value []byte, end int) (int, bool, error) {
	if err := t.hold(entityCost + len(key) + len(value)); err != nil {
		return 0, false, err
	}
	if _, ok := t.values[key]; !ok && !predefinedEntities[key] {
		t.values[key] = value
	}
	return end, true, nil
}

// replacementText returns the replacement text of the literal entity
// value v (XML 1.0, 4.5): v with its character references decoded and
// its general entity references kept; v itself when it holds no
// character reference. A parameter-entity reference inside the value
// does not read as XML in an internal subset (2.8, WFC: PEs in Internal
// Subset), nor does a character reference to a character XML forbids.
func replacementText(v []byte) ([]byte, bool) {
	if bytes.IndexByte(v, '%') >= 0 {
		return nil, false
	}
	at := bytes.Index(v, []byte("&#"))
	if at < 0 {
		return v, true
	}
	out := make([]byte, 0, len(v))
	for at >= 0 {
		out = append(out, v[:at]...)
		r, n, ok := charRef(v, at)
		if !ok {
			return nil, false
		}
		out = utf8.AppendRune(out, r)
		v = v[n:]
		at = bytes.Index(v, []byte("&#"))
	}
	return append(out, v...), true
}

// charRef decodes the character reference of s at i, &#N; or &#xH;
// (XML 1.0, 4.1), and returns where it ends; false for one that does not
// name a character XML allows (2.2, WFC: Legal Character).
func charRef(s []byte, i int) (rune, int, bool) {
	j, base := i+2, 10
	if j < len(s) && s[j] == 'x' {
		j, base = j+1, 16
	}
	end := bytes.IndexByte(s[j:], ';')
	if end <= 0 || end > 8 {
		return 0, 0, false
	}
	n, err := strconv.ParseUint(string(s[j:j+end]), base, 32)
	if err != nil || n > utf8.MaxRune {
		return 0, 0, false
	}
	r := rune(n) // fits rune: at most utf8.MaxRune, checked above
	if r < 0x20 && r != 0x9 && r != 0xA && r != 0xD || r >= 0xD800 && r <= 0xDFFF || r == 0xFFFE || r == 0xFFFF {
		return 0, 0, false
	}
	return r, j + end + 1, true
}

// expander writes the text after the DOCTYPE with its entity references
// expanded, or only measures what it would write.
type expander struct {
	ctx context.Context //nolint:containedctx // lives for one expansion
	t   *entityTable
	// written counts the bytes written, and out receives them when write is
	// set. The pass that only measures charges what it reads and writes, due
	// being what it has not charged yet.
	written, due int
	out          []byte
	write        bool
	// references counts the references met, to look at ctx now and then.
	references int
	// expansions counts the non-empty expansions the current reference
	// in content has set off; err is the first error met.
	expansions int
	err        error
}

// charge adds n bytes read or written to what the measuring pass charges,
// [chargeStep] of them at a time: a drawing may refer to entities of a few
// bytes by the million.
func (e *expander) charge(n int) {
	if e.write {
		return
	}
	if e.due += n; e.due >= chargeStep {
		e.err = e.settle()
	}
}

// settle charges what is due.
func (e *expander) settle() error {
	n := e.due
	e.due = 0
	return cmp.Or(e.err, e.t.hold(n))
}

// referenceCost is what a reference to an entity is charged.
const referenceCost = 64

// refer counts a reference, charged [referenceCost] for the time it takes where it
// may add nothing, and stops once ctx ends.
func (e *expander) refer() {
	e.charge(referenceCost)
	if e.references++; e.references%chargeStep == 0 && e.err == nil {
		e.err = e.ctx.Err()
	}
}

// emit writes b.
func (e *expander) emit(b []byte) {
	if e.err != nil {
		return
	}
	e.written += len(b)
	if e.write {
		e.out = append(e.out, b...)
	}
	e.charge(len(b))
}

// content reads s as content (XML 1.0, 3.1) and writes it with the
// references to declared entities expanded; depth is 0 for the document,
// else the nesting of the replacement text s is.
func (e *expander) content(s []byte, depth int) error {
	e.charge(len(s))
	for len(s) > 0 && e.err == nil {
		k := bytes.IndexAny(s, "<&")
		if k < 0 {
			e.emit(s)
			break
		}
		e.emit(s[:k])
		s = s[k:]
		if s[0] == '<' {
			s = s[e.markup(s):]
			continue
		}
		e.refer()
		name, n, ok := refName(s, 1)
		v, declared := e.t.values[string(name)]
		if !ok || !declared {
			// A character reference, a predefined or an undeclared
			// entity, or a lone ampersand: the HTML parser's.
			e.emit(s[:1])
			s = s[1:]
			continue
		}
		s = s[n:]
		if len(v) == 0 {
			continue
		}
		if depth == 0 {
			e.expansions = 0
		}
		e.expansions++
		if e.expansions > maxEntityExpansions {
			return ErrEntityNesting
		}
		if err := e.content(v, depth+1); err != nil {
			return err
		}
	}
	return e.err
}

// markup writes the markup that starts s, at its <, and returns its
// length: a comment, a CDATA section, a processing instruction or a
// declaration as it stands, a tag with the references of its quoted
// attribute values expanded. Markup that does not end runs to the end
// of s.
func (e *expander) markup(s []byte) int {
	for _, d := range [...][2]string{{"<!--", "-->"}, {"<![CDATA[", "]]>"}, {"<?", "?>"}, {"<!", ">"}} {
		if bytes.HasPrefix(s, []byte(d[0])) {
			n := len(s)
			if end := bytes.Index(s[len(d[0]):], []byte(d[1])); end >= 0 {
				n = len(d[0]) + end + len(d[1])
			}
			e.emit(s[:n])
			return n
		}
	}
	from := 0
	for i := 1; i < len(s); i++ {
		switch c := s[i]; c {
		case '>':
			e.emit(s[from : i+1])
			return i + 1
		case '"', '\'':
			end := bytes.IndexByte(s[i+1:], c)
			if end < 0 {
				e.emit(s[from:])
				return len(s)
			}
			e.emit(s[from : i+1])
			e.attribute(s[i+1 : i+1+end])
			i += 1 + end
			from = i
		}
	}
	e.emit(s[from:])
	return len(s)
}

// attribute writes the attribute value v with each reference to a
// declared entity replaced by its replacement text as it stands, written
// so that the HTML parser, which decodes the value again, reads it as
// that text.
func (e *expander) attribute(v []byte) {
	for len(v) > 0 && e.err == nil {
		k := bytes.IndexByte(v, '&')
		if k < 0 {
			e.emit(v)
			return
		}
		e.emit(v[:k])
		v = v[k:]
		e.refer()
		name, n, ok := refName(v, 1)
		r, declared := e.t.values[string(name)]
		if !ok || !declared {
			e.emit(v[:1])
			v = v[1:]
			continue
		}
		v = v[n:]
		e.charge(len(r))
		for len(r) > 0 && e.err == nil {
			k := bytes.IndexAny(r, `&"'`)
			if k < 0 {
				e.emit(r)
				break
			}
			e.emit(r[:k])
			e.emit([]byte(attributeEscapes[r[k]]))
			r = r[k+1:]
		}
	}
}

// attributeEscapes writes the characters of a replacement text the HTML
// parser would read otherwise in an attribute value.
var attributeEscapes = map[byte]string{'&': "&amp;", '"': "&#34;", '\'': "&#39;"}

// skipSpace returns the index of the first byte of s from i that is not
// XML white space (XML 1.0, 2.3, S).
func skipSpace(s []byte, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	return i
}

// skipMarkup returns the index after the > that closes the declaration of
// s from i, a > inside a quoted literal skipped; false when none does.
func skipMarkup(s []byte, i int) (int, bool) {
	for ; i < len(s); i++ {
		switch s[i] {
		case '>':
			return i + 1, true
		case '"', '\'':
			end := bytes.IndexByte(s[i+1:], s[i])
			if end < 0 {
				return 0, false
			}
			i += 1 + end
		}
	}
	return 0, false
}

// xmlName reads the XML name of s at i (XML 1.0, 2.3, Name) and returns
// it and where it ends; false for none.
func xmlName(s []byte, i int) (string, int, bool) {
	j := nameEnd(s, i)
	return string(s[i:j]), j, j > i
}

// nameEnd returns where the XML name of s at i ends, i for none, a byte
// at or past 0x80 taken as a name character (XML 1.0, 2.3, NameChar).
func nameEnd(s []byte, i int) int {
	j := i
	for j < len(s) {
		c := s[j]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == ':' || c >= 0x80
		other := c >= '0' && c <= '9' || c == '-' || c == '.'
		if !letter && (j == i || !other) {
			break
		}
		j++
	}
	return j
}

// refName reads the name of an entity reference of s at i, after its & or
// %, and returns it and where the reference ends, after its ;; false
// when no name followed by ; is there (XML 1.0, 4.1). The name aliases s.
func refName(s []byte, i int) ([]byte, int, bool) {
	j := nameEnd(s, i)
	if j == i || j >= len(s) || s[j] != ';' {
		return nil, 0, false
	}
	return s[i:j], j + 1, true
}
