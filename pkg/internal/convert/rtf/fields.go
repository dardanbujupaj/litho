package rtf

import (
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// field is a field being read (RTF 1.9.1, Fields).
type field struct {
	begin *ooxml.Element
	// code is set while its instructions are read, result once its result
	// started.
	code, result bool
	// shown is set once the result holds text.
	shown bool
	// text is the start of the instructions.
	text string
}

// maxSymbolCode caps the instructions kept to read a SYMBOL from. Anti-DoS
// guard, not spec-mandated: a SYMBOL states a code, a font and a size, far
// under it.
const maxSymbolCode = 256

// symbolField returns the character a SYMBOL field stands for (17.16.5.64
// SYMBOL), nil for another field: Word draws it from the instructions, and
// the field states no result. It is nil too where a result shows text, which
// stands for the character.
func (r *reader) symbolField(f *field) *ooxml.Element {
	args := strings.Fields(f.text)
	if f.shown || len(args) < 2 || !strings.EqualFold(args[0], "SYMBOL") {
		return nil
	}
	code, err := strconv.ParseUint(args[1], 0, 16)
	if err != nil {
		return nil
	}
	_, font, _ := strings.Cut(f.text, `\f`)
	font = strings.TrimSpace(font)
	if q, ok := strings.CutPrefix(font, `"`); ok {
		font, _, _ = strings.Cut(q, `"`)
	} else {
		font, _, _ = strings.Cut(font, " ")
	}
	return r.attrs("sym", "font", font, "char", strconv.FormatUint(code, 16))
}

func (r *reader) openField() {
	g := r.group()
	if g.dest != inBody {
		return
	}
	f := &field{begin: r.attrs("fldChar", "fldCharType", "begin")}
	r.addElem(f.begin)
	r.fields = append(r.fields, f)
	r.onClose(func() { r.endField(f) })
}

// endField ends f and the fields open in it.
func (r *reader) endField(f *field) {
	// The innermost field is the one that ends, but in a source that nests
	// its groups wrong.
	for i, o := range slices.Backward(r.fields) {
		if o != f {
			continue
		}
		for _, o := range r.fields[i:] {
			o.code = false
		}
		sym := r.symbolField(f)
		for j := len(r.fields) - 1; j >= i; j-- {
			r.addElem(r.attrs("fldChar", "fldCharType", "end"))
		}
		r.fields = r.fields[:i]
		if sym != nil {
			r.addElem(sym)
		}
		return
	}
}

func (r *reader) openCode() {
	g := r.group()
	n := len(r.fields)
	if n == 0 || g.dest != inBody {
		r.skip()
		return
	}
	f := r.fields[n-1]
	f.code = true
	r.onClose(func() {
		r.endRun()
		f.code = false
	})
}

func (r *reader) openResult() {
	n := len(r.fields)
	if n == 0 {
		return
	}
	if f := r.fields[n-1]; !f.result {
		f.code, f.result = false, true
		r.addElem(r.attrs("fldChar", "fldCharType", "separate"))
	}
}

// simpleField adds the field a control word stands for, showing result.
func (r *reader) simpleField(code, result string) {
	r.addElem(r.attrs("fldChar", "fldCharType", "begin"))
	e := r.el("instrText")
	e.Text, e.Attrs = " "+code+" ", preserve
	r.addElem(e)
	r.addElem(r.attrs("fldChar", "fldCharType", "separate"))
	if result != "" {
		r.addText(result)
	}
	r.addElem(r.attrs("fldChar", "fldCharType", "end"))
}

// form is a form field being read (RTF 1.9.1, Form Fields).
type form struct {
	kind, result, def int
	name, text        string
	entries           []string
}

// maxEntries caps the entries of a drop-down list the reader keeps, as many
// as Word does.
const maxEntries = 25

func (r *reader) openForm() {
	n := len(r.fields)
	if n == 0 {
		r.skip()
		return
	}
	r.group().dest = inForm
	f := &form{result: -1, def: -1}
	r.form = f
	begin := r.fields[n-1].begin
	r.onClose(func() {
		data := r.el("ffData", r.val("name", f.name), r.el("enabled"))
		add := func(e *ooxml.Element) { data.Children = append(data.Children, e) }
		switch f.kind {
		case 0:
			e := r.el("textInput")
			if f.text != "" {
				e.Children = append(e.Children, r.val("default", f.text))
			}
			add(e)
		case 1:
			e := r.el("checkBox", r.el("sizeAuto"))
			on := f.def
			if f.result == 0 || f.result == 1 {
				on = f.result
			}
			e.Children = append(e.Children, r.val("default", strconv.Itoa(max(f.def, 0))), r.val("checked", strconv.Itoa(max(on, 0))))
			add(e)
		case 2:
			at := f.def
			if f.result >= 0 && f.result < maxEntries {
				at = f.result
			}
			e := r.el("ddList", r.val("result", strconv.Itoa(max(at, 0))))
			for _, s := range f.entries {
				e.Children = append(e.Children, r.val("listEntry", s))
			}
			add(e)
		}
		begin.Children = append(begin.Children, data)
	})
}

func (r *reader) formWord(w string, v int) {
	switch f := r.form; w {
	case "fftype":
		f.kind = v
	case "ffres":
		f.result = v
	case "ffdefres":
		f.def = v
	}
}

func (r *reader) formText(w, s string) {
	switch f := r.form; w {
	case "ffname":
		f.name = s
	case "ffdeftext":
		f.text = s
	case "ffl":
		if len(f.entries) < maxEntries {
			f.entries = append(f.entries, s)
		}
	}
}

// noteName is the name of the note the story is in: "footnote" or
// "endnote".
func (r *reader) noteName() string {
	if r.story.endnote || !r.doc.pageNotes {
		return "endnote"
	}
	return "footnote"
}

// openNote starts a footnote or an endnote. A footnote prints at the end of
// the document unless the source places it on its page: Word makes it an
// endnote. The converter says what it makes of one in a header or in another
// note, where Word's own commands put none.
func (r *reader) openNote() {
	if r.story.kind == remarkStory {
		r.warn(warn.ContentUnsupported, warn.Omitted, "a note in a comment is left out")
		r.skip()
		return
	}
	holder := r.story
	auto := holder.noteRef
	holder.noteRef = false
	// The note's group gets back what it opened with: the reference and the
	// text before it are formatted by the holder's paragraph.
	props, para := r.group().char, r.group().para
	s := &story{part: "word/footnotes.xml", charge: &r.other, kind: noteStory}
	// Pictures are related to the part the note ends in; \ftnalt changes it.
	if !r.doc.pageNotes {
		s.part = "word/endnotes.xml"
	}
	r.push(s, func(blocks []*ooxml.Element) {
		i, name := 0, "footnote"
		if s.endnote || !r.doc.pageNotes {
			i, name = 1, "endnote"
		}
		id := strconv.Itoa(len(r.notes[i]) + 1)
		r.notes[i] = append(r.notes[i], setAttrs(r.el(name, blocks...), "id", id))
		r.group().char, r.group().para = props, para
		ref := r.attrs(name+"Reference", "id", id)
		if !auto {
			ref.Attrs = append(ref.Attrs, attr("customMarkFollows", "1"))
		}
		r.addElem(ref)
	})
}

// remarks are the comments of the source (RTF 1.9.1, Comments
// (Annotations)).
type remarks struct {
	comments []*ooxml.Element
	initials string
	writer   string
	// remark is the id the \atnref of the comment being read names, "" for
	// none.
	remark string
}

func (r *reader) remarkDest(w string) bool {
	switch w {
	case "atnid":
		r.gather(func(s string) { r.initials = s })
	case "atnauthor":
		r.gather(func(s string) { r.writer = s })
	case "atrfstart":
		r.gather(func(s string) { r.addMark(r.attrs("commentRangeStart", "id", "r"+s)) })
	case "atrfend":
		r.gather(func(s string) { r.addMark(r.attrs("commentRangeEnd", "id", "r"+s)) })
	case "atnref":
		r.gather(func(s string) { r.remark = "r" + s })
	case "annotation":
		if r.story.kind == remarkStory {
			r.warn(warn.ContentUnsupported, warn.Omitted, "a comment in a comment is left out")
			r.skip()
			return true
		}
		r.remark = ""
		props, para := r.group().char, r.group().para
		r.push(&story{part: "word/comments.xml", charge: &r.other, kind: remarkStory}, func(blocks []*ooxml.Element) {
			id := r.remark
			if id == "" {
				id = "c" + strconv.Itoa(len(r.comments))
			}
			r.comments = append(r.comments, setAttrs(r.el("comment", blocks...), "id", id, "author", strings.TrimSpace(r.writer), "initials", r.initials))
			r.group().char, r.group().para = props, para
			r.addElem(r.attrs("commentReference", "id", id))
		})
	default:
		r.skip()
	}
	return true
}
