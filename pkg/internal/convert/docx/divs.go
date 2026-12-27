package docx

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// maxDivs caps the HTML divisions read. Anti-DoS guard, not spec-mandated:
// Word keeps one a div element of the page a document was opened from or
// pasted, a few hundred at most.
const maxDivs = 1 << 16

// divMargins are the left and right margins of an HTML division, in points,
// those of the divisions around it included.
type divMargins struct{ left, right float64 }

// readDivs reads the margins of the HTML divisions a web settings part
// keeps (ECMA-376 Part 1, 17.15.2.8 divs), which the paragraphs and table
// rows of a document opened from a web page name (17.3.1.10 divId, 17.4.9
// divId). A division inside another lies in it (17.15.2.9 divsChild).
//
// # Corpus evidence
//
//   - openxmlsdk/docx v2FxTestFiles/ForTestCase/footnote.docx: Word sets
//     the paragraphs, the list items and the tables of a division of
//     marLeft 750 and marRight 150 37.5 points further right, its lines
//     7.5 points short of the right margin, and its right tab stops where
//     the page's margin puts them.
func readDivs(root *ooxml.Element) map[string]divMargins {
	divs := map[string]divMargins{}
	var read func(list *ooxml.Element, around divMargins)
	read = func(list *ooxml.Element, around divMargins) {
		for _, e := range list.Kids() {
			if !e.Is(w, "div") || len(divs) >= maxDivs {
				continue
			}
			left, _ := ooxml.Twips(attrOr(e.Child(w, "marLeft"), "val"))
			right, _ := ooxml.Twips(attrOr(e.Child(w, "marRight"), "val"))
			m := divMargins{around.left + left, around.right + right}
			divs[strings.TrimSpace(attrOr(e, "id"))] = m
			read(e.Child(w, "divsChild"), m)
		}
	}
	read(root.Child(w, "divs"), divMargins{})
	return divs
}

// divOf returns the margins of the division the properties e of a paragraph
// or a table row name, none inside a table cell, whose table has them.
func (d *document) divOf(e *ooxml.Element) divMargins {
	id := e.Child(w, "divId")
	if id == nil || d.inCell > 0 {
		return divMargins{}
	}
	return d.divs[strings.TrimSpace(attrOr(id, "val"))]
}

// indent adds the margins to the indents of the paragraph properties pp.
func (m divMargins) indent(pp *paraProps) {
	for _, f := range []struct {
		dst **float64
		v   float64
	}{{&pp.indLeft, m.left}, {&pp.indRight, m.right}} {
		if f.v != 0 && *f.dst != nil {
			f.v += **f.dst
		}
		if f.v != 0 {
			*f.dst = new(f.v)
		}
	}
}
