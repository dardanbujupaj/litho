package rtf

import (
	"context"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/rtf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// noHold is what the parts beside the main one hold of the memory budget:
// their charge stays until the conversion ends.
var noHold office.TreeHold

// Open reads the RTF document src holds into the parts of the DOCX package
// that says the same, with what the reading warned of. A source that does not
// start as an RTF document fails with office.ErrMalformed, and one of more
// than maxParsed bytes but for the data of its pictures and objects with
// limits.ErrInputTooLarge, zero for no cap. src outlives the package.
func Open(ctx context.Context, src *office.Source, maxParsed int64) (*ooxml.Package, []typeset.Warning, error) {
	return open(ctx, src, "", maxParsed)
}

// OpenChunk is [Open] of a document that flows in another: its styles state
// all of their formatting and have names that start with prefix, so that
// the defaults and the styles of the other document do not change it.
func OpenChunk(ctx context.Context, src *office.Source, prefix string) (*ooxml.Package, []typeset.Warning, error) {
	return open(ctx, src, prefix, 0)
}

func open(ctx context.Context, src *office.Source, prefix string, maxParsed int64) (*ooxml.Package, []typeset.Warning, error) {
	if head := strings.TrimLeft(strings.TrimPrefix(string(src.Head(64)), "\uFEFF"), " \t\r\n"); !strings.HasPrefix(head, rtf.Signature) {
		return nil, nil, fmt.Errorf("%w: not an RTF document", office.ErrMalformed)
	}
	r := newReader(ctx, src)
	r.chunk, r.maxParsed = prefix, maxParsed
	if err := r.read(); err != nil {
		return nil, nil, fmt.Errorf("reading the RTF document: %w", err)
	}
	if err := r.assemble(); err != nil {
		return nil, nil, fmt.Errorf("reading the RTF document: %w", err)
	}
	return r.pkg, r.warnings, nil
}

// assemble makes the package of what was read.
func (r *reader) assemble() error {
	body := r.el("body", append(r.story.blocks, r.sectPr())...)
	r.story.blocks = nil
	root := r.el("document", body)
	if r.backing != "" {
		root.Children = append([]*ooxml.Element{r.attrs("background", "color", r.backing)}, root.Children...)
	}
	hold := r.hold(&r.body)
	r.story.charge = &r.other
	add := func(kind, name string, e *ooxml.Element) {
		if e != nil {
			r.relate(mainPart, kind, name)
			r.fail(r.pkg.AddTree(name, e, noHold))
		}
	}
	r.pkg.Relate("", ooxml.Relationship{ID: "rId1", Type: ooxml.RelOfficeDocument, Target: mainPart})
	r.fail(r.pkg.AddTree(mainPart, root, hold))
	add(ooxml.RelStyles, "word/styles.xml", r.styleSheet())
	add(ooxml.RelFontTable, "word/fontTable.xml", r.fontTable())
	add(ooxml.RelNumbering, "word/numbering.xml", r.numbering())
	add(ooxml.RelSettings, "word/settings.xml", r.settings())
	if n := r.notes[0]; len(n) > 0 {
		add(ooxml.RelFootnotes, "word/footnotes.xml", r.el("footnotes", n...))
	}
	if n := r.notes[1]; len(n) > 0 {
		add(ooxml.RelEndnotes, "word/endnotes.xml", r.el("endnotes", n...))
	}
	if len(r.comments) > 0 {
		add(ooxml.RelComments, "word/comments.xml", r.el("comments", r.comments...))
	}
	if len(r.info) > 0 {
		const name = "docProps/core.xml"
		core := r.ns(ooxml.NSCP, "coreProperties")
		for _, p := range [...]struct{ key, space, local string }{
			{"title", ooxml.NSDC, "title"},
			{"author", ooxml.NSDC, "creator"},
			{"subject", ooxml.NSDC, "subject"},
			{"keywords", ooxml.NSCP, "keywords"},
			{"doccomm", ooxml.NSDC, "description"},
		} {
			if v := r.info[p.key]; v != "" {
				e := r.ns(p.space, p.local)
				e.Text = v
				core.Children = append(core.Children, e)
			}
		}
		r.pkg.Relate("", ooxml.Relationship{ID: "rId2", Type: ooxml.RelCoreProperties, Target: name})
		r.fail(r.pkg.AddTree(name, core, noHold))
	}
	r.hold(&r.other)
	r.fail(r.ctx.Err())
	return r.err
}

// compatMode is the version of Word whose layout an RTF source asks for: it
// has no way to state one, so Word lays it out in its compatibility mode.
const compatMode = "12"

// oldLayout are the words that turn a rule of the layout of Word 97 and
// earlier off, with the compatibility setting of a DOCX file that turns it on:
// a source without the word has the rule.
var oldLayout = [...]struct{ word, compat string }{
	{"noultrlspc", "ulTrailSpace"},
	{"dntblnsbdb", "balanceSingleByteDoubleByteWidth"},
	{"nospaceforul", "spaceForUL"},
	{"expshrtn", "doNotExpandShiftReturn"},
}

// settings returns the w:settings of the source.
func (r *reader) settings() *ooxml.Element {
	out := r.el("settings", r.val("defaultTabStop", num(max(r.doc.tab, 0))))
	add := func(e *ooxml.Element) { out.Children = append(out.Children, e) }
	if r.doc.facing {
		add(r.el("evenAndOddHeaders"))
	}
	if r.doc.mirror {
		add(r.el("mirrorMargins"))
	}
	if r.doc.gutterTop {
		add(r.el("gutterAtTop"))
	}
	if r.doc.sectionEndnote {
		add(r.el("endnotePr", r.val("pos", "sectEnd")))
	}
	compat := r.el("compat")
	for _, o := range oldLayout {
		if !r.doc.modern[o.word] {
			compat.Children = append(compat.Children, r.el(o.compat))
		}
	}
	if !r.doc.collapse {
		compat.Children = append(compat.Children, r.el("doNotUseHTMLParagraphAutoSpacing"))
	}
	if !r.doc.keepMark {
		compat.Children = append(compat.Children, r.el("splitPgBreakAndParaMark"))
	}
	for _, c := range r.doc.compat {
		compat.Children = append(compat.Children, r.el(c))
	}
	compat.Children = append(compat.Children, r.attrs("compatSetting", "name", "compatibilityMode", "uri", "http://schemas.microsoft.com/office/word", "val", compatMode))
	add(compat)
	if l := r.language(); l != "" {
		add(r.attrs("themeFontLang", "val", l))
	}
	return out
}
