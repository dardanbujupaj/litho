package sheet

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// applyPrintNames returns doc with the print areas and the print titles of
// the sheets that print that formulas compute ([Document.PrintNames]): a
// formula gives one range, a union of them, or a name of either. A name
// whose formula is not computed prints as if it were not defined, with a
// warning; so does, as in Excel, one whose formula gives an error. The
// formulas read the results of the cells' own, and are charged together as
// those of the conditional formats are ([formulaEval.evalAt]). doc is not
// changed.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: LoanAmortization_TP10073881.xltx prints
//     OFFSET(Full_Print,0,0,Last_Row), names of a range and of a formula
//     that reads the loan's amount: without one Excel prints the 17 rows of
//     its heading on one page, not the 480 of its schedule.
func (b *builder) applyPrintNames(doc *Document) (*Document, error) {
	if len(doc.PrintNames) == 0 {
		return doc, nil
	}
	printed, err := printedSheets(doc, b.opts)
	if err != nil {
		return nil, err
	}
	e := newFormulaEval(b.ctx, doc)
	e.whole, e.fileName, e.now, e.locale = true, b.opts.SourceFileName, b.opts.PrintDate, b.opts.Locale
	out := *doc
	out.PrintNames, out.Sheets = nil, append([]*Sheet(nil), doc.Sheets...)
	for _, n := range doc.PrintNames {
		if n.Sheet >= len(printed) || n.Sheet >= 0 && !printed[n.Sheet] {
			continue
		}
		e.why = ""
		areas, ok := e.union(n.Formula, max(n.Sheet, 0), 0)
		if e.err != nil {
			return nil, e.err
		}
		if !ok || e.why != "" {
			b.warn(warn.ContentUnsupported, warn.Approximated, printNameMessage(doc, n, e.why))
			continue
		}
		set := map[int]*Sheet{}
		for _, a := range areas {
			if n.Sheet >= 0 && a.sheet != n.Sheet || out.Sheets[a.sheet] == nil {
				continue
			}
			sh := set[a.sheet]
			if sh == nil {
				c := *out.Sheets[a.sheet]
				c.Page.PrintAreas = append([]Range(nil), c.Page.PrintAreas...)
				sh = &c
				set[a.sheet], out.Sheets[a.sheet] = sh, sh
			}
			sh.Page.AddPrintName(n.Name, a.rg)
		}
	}
	return &out, nil
}

// AddPrintName adds to ps the range rg of the name of a sheet's print areas
// or print titles. A title range of every column repeats its rows, and one
// of every row its columns, unless ps repeats some already.
func (ps *PageSetup) AddPrintName(name string, rg Range) {
	switch {
	case strings.EqualFold(name, PrintAreaName):
		ps.PrintAreas = append(ps.PrintAreas, rg)
	case rg.FirstColumn == 0 && rg.LastColumn == maxColumns-1:
		if ps.RepeatRows == nil {
			ps.RepeatRows = &rg
		}
	case rg.FirstRow == 0 && rg.LastRow == maxRows-1:
		if ps.RepeatColumns == nil {
			ps.RepeatColumns = &rg
		}
	}
}

// printNameMessage says that the formula of the print name n of doc is not
// computed, and why.
func printNameMessage(doc *Document, n DefinedName, why string) string {
	what, prints := "print area", "the whole sheet prints"
	if !strings.EqualFold(n.Name, PrintAreaName) {
		what, prints = "print titles", "no row or column repeats for it"
	}
	of := "the workbook"
	if n.Sheet >= 0 && doc.Sheets[n.Sheet] != nil {
		of = fmt.Sprintf("sheet %q", warn.Shown(doc.Sheets[n.Sheet].Name))
	}
	return fmt.Sprintf("the %s of %s (%s) is the formula %q, which is not computed: %s; %s", what, of, n.Name, warn.Shown(n.Formula), cmp.Or(why, "litho does not read it"), prints)
}

// SplitUnion splits a formula at the commas outside quotes and parentheses,
// into the parts of the union of references it is.
func SplitUnion(s string) []string {
	var out []string
	depth, start, quote := 0, 0, byte(0)
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth <= 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// union returns the ranges the formula f, read by the sheet s, gives: those
// of each part of a union (ECMA-376 Part 1, 18.17.2.2, the reference
// operator ","), in order, none for an error value. It is false when a part
// is not computed or gives a value that is no reference.
func (e *formulaEval) union(f string, s, depth int) ([]frange, bool) {
	if depth >= maxFormulaDepth {
		e.why = fmt.Sprintf("it nests more than %d deep, or a name in it refers to itself", maxFormulaDepth)
		return nil, false
	}
	var out []frange
	for _, part := range SplitUnion(f) {
		part = strings.TrimSpace(part)
		inner, ok := e.definedName(s, part)
		if !ok && strings.HasPrefix(part, "(") {
			// A union in parentheses.
			inner, ok = strings.CutSuffix(part[1:], ")")
		}
		if ok {
			if e.reads += readsPerName; !e.charge(inner) {
				return nil, false
			}
			more, ok := e.union(inner, s, depth+1)
			if !ok {
				return nil, false
			}
			out = append(out, more...)
			continue
		}
		v, ok := e.evalAt(part, s, 0, 0, 0, 0)
		if !ok {
			return nil, false
		}
		at, ok := v.ref()
		switch {
		case ok && (at.rg.LastRow >= maxRows || at.rg.LastColumn >= maxColumns):
			e.why = "it reaches past the edge of the sheet"
			return nil, false
		case ok:
			out = append(out, at)
		case v.v.Kind != Error:
			e.why = "it gives a value, not cells"
			return nil, false
		}
	}
	return out, true
}
