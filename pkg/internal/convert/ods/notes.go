package ods

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// note adds the note an office:annotation of the cell at row and col
// carries (ODF 1.3, Part 3, 14.1) to the sheet: its paragraphs, a line
// each, as Calc prints a note; whether Calc shows it on the sheet
// (office:display). The page style says whether the notes print
// (sheet.PageSetup Notes).
func (r *reader) note(sh *sheet.Sheet, a *odf.Element, row, col int) {
	var paras []string
	for _, p := range a.Children {
		if p.Is(odf.NSText, "p") || p.Is(odf.NSText, "h") {
			var sb strings.Builder
			r.noteRun(p, &sb, 0)
			paras = append(paras, sb.String())
		}
	}
	text := strings.Join(paras, "\n")
	if err := sheet.ChargeNote(limits.BudgetFrom(r.ctx), text); err != nil {
		r.stop(err)
		return
	}
	sh.Notes = append(sh.Notes, sheet.Note{Row: row, Column: col, Text: text, Shown: a.A(odf.NSOffice, "display") == "true", Comment: r.noteComment(a)})
}

// noteComment returns the comment the annotation of the note a writes
// when the conversion writes them, nil otherwise: its author (dc:creator), its date (dc:date) and
// its paragraphs, one a line (ODF 1.3, Part 3, 14.1). Calc keeps no
// thread: a note has no reply and no resolved state. A note without text
// writes none, as its annotation would say nothing.
func (r *reader) noteComment(a *odf.Element) *typeset.Comment {
	if !r.annotate {
		return nil
	}
	body := strings.ToValidUTF8(odf.AnnotationText(limits.BudgetFrom(r.ctx), a), "\uFFFD")
	author := strings.ToValidUTF8(a.Child(odf.NSDC, "creator").TextContent(), "\uFFFD")
	if strings.TrimSpace(body) == "" {
		return nil
	}
	c := &typeset.Comment{Author: author, Text: body}
	c.Date, c.Zoned = office.CommentDate(a.Child(odf.NSDC, "date").TextContent())
	return c
}

// noteRun writes the text of a note's paragraph el to sb: a text:s as its
// spaces, a text:tab as a tab, a text:line-break as a line feed (ODF 1.3,
// Part 3, 6.1), spans and links entered.
func (r *reader) noteRun(el *odf.Element, sb *strings.Builder, depth int) {
	if depth > odf.MaxDepth {
		return
	}
	for _, k := range el.Children {
		switch {
		case k.IsText():
			sb.WriteString(k.Text)
		case k.Is(odf.NSText, "s"):
			sb.WriteString(r.spaces(k))
		case k.Is(odf.NSText, "tab"):
			sb.WriteByte('\t')
		case k.Is(odf.NSText, "line-break"):
			sb.WriteByte('\n')
		case k.Name.Space == odf.NSText:
			r.noteRun(k, sb, depth+1)
		}
	}
}
