package office

import (
	"fmt"
	"iter"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// MaxNotePasses caps the layouts that renumber the footnotes numbered on
// each page. Anti-DoS guard, not spec-mandated: a number set once its page
// is known moves a call to another page rarely; a second layout settles it.
const MaxNotePasses = 2

// NoteNumbersMessage is the warning of the footnotes the last of the layouts
// [MaxNotePasses] allows leaves with another number than their page's: the
// number itself moves the call to another page.
var NoteNumbersMessage = fmt.Sprintf("the footnote numbers of a page still moved after %d layouts and keep the last ones", MaxNotePasses+1)

// PageNote is a footnote numbered on each page.
type PageNote struct {
	// Call is the ID of the note's call, and Texts are the text nodes that
	// draw its number.
	Call  string
	Texts []*layout.Node
	// Label returns the number of the nth note of a page, from 1, as the
	// note's format writes it.
	Label func(n int) string
}

// PageNotes are the footnotes of a document numbered on each page, in
// document order.
type PageNotes []*PageNote

// Renumber numbers the notes from where their calls landed, anchors the
// layout's: the notes whose calls share a page count from their start on
// that page, in document order. It reports whether a number changed, which
// calls for another layout.
//
// # Corpus evidence
//
//   - litho/docx footnotes-formats-sections: Word numbers the three notes
//     of a page of a section restarting on each page in chicago *, † and
//     ‡, the count of the notes before them set aside.
//   - probe, odt: Writer numbers the footnotes of three pages under
//     text:start-numbering-at page 1 and 2, 1 and 2, then 1, and under
//     chapter 1, 2 and 3 then 1 and 2 after a heading of outline level 1,
//     whatever their saved citations say.
func (ns PageNotes) Renumber(anchors map[string]typeset.Dest) bool {
	changed := false
	for t, label := range ns.labels(anchors) {
		if t.Text != label {
			t.Text, changed = label, true
		}
	}
	return changed
}

// Settled reports whether every note has the number of the page its call
// landed on, anchors the layout's.
func (ns PageNotes) Settled(anchors map[string]typeset.Dest) bool {
	for t, label := range ns.labels(anchors) {
		if t.Text != label {
			return false
		}
	}
	return true
}

// labels yields the text nodes that draw the notes' numbers, each with the
// number the page of its call in anchors gives it.
func (ns PageNotes) labels(anchors map[string]typeset.Dest) iter.Seq2[*layout.Node, string] {
	return func(yield func(*layout.Node, string) bool) {
		page, n := -1, 0
		for _, pn := range ns {
			dest, ok := anchors[pn.Call]
			if !ok {
				continue
			}
			if dest.Page != page {
				page, n = dest.Page, 0
			}
			n++
			label := pn.Label(n)
			for _, t := range pn.Texts {
				if !yield(t, label) {
					return
				}
			}
		}
	}
}
