package sheet

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxCriterionLen is the longest criterion Excel compares, in characters:
// past it the function is not computed.
const maxCriterionLen = 255

// criterion is what a conditional function asks of a cell: SUMIF, COUNTIF and
// the others of [conditionalFunctions] (ECMA-376 Part 1, 18.17.7,
// SUMIF; ODF 1.3 Part 4, Criterion).
type criterion struct {
	// op is the comparison, "=" when the criterion names none.
	op string
	v  Value
	// pattern is the text of a criterion with wildcards, in lower case.
	pattern []rune
	// typed takes a text that types the number v as that number.
	typed bool
	// blank asks for a cell that holds nothing, or, negated by op, one that
	// holds something.
	blank bool
}

// readCriterion reads the criterion v gives, false for one the evaluator does
// not read: a date, a percentage or a currency typed as text, whose reading
// depends on the reader's language, and, outside Excel's rules, a text with a
// character that a document may take as a wildcard or a regular expression.
func readCriterion(v Value, excel bool) (criterion, bool) {
	switch v.Kind {
	case Empty:
		// An empty cell counts as 0.
		return criterion{op: "=", v: Value{Kind: Number}}, true
	case Number, Bool, Error:
		return criterion{op: "=", v: v, typed: excel}, true
	case Text:
	}
	if len(v.Text) > maxCriterionLen && utf8.RuneCountInString(v.Text) > maxCriterionLen {
		return criterion{}, false
	}
	c, rest := criterion{op: "="}, v.Text
	named := false
	for _, op := range []string{"<>", "<=", ">=", "=", "<", ">"} {
		if r, ok := strings.CutPrefix(rest, op); ok {
			c.op, rest, named = op, r, true
			break
		}
	}
	equality := c.op == "=" || c.op == "<>"
	if rest == "" {
		c.blank = true
		return c, equality || !named
	}
	if n, ok := typedNumber(rest); ok {
		c.v, c.typed = Value{Kind: Number, Number: n}, true
		return c, true
	}
	if strings.ContainsAny(rest, "0123456789") && strings.Trim(rest, "0123456789-+/:.,%$€£¥ ") == "" {
		return criterion{}, false
	}
	switch {
	case strings.EqualFold(rest, "TRUE"):
		c.v = Value{Kind: Bool, Number: 1}
		return c, true
	case strings.EqualFold(rest, "FALSE"):
		c.v = Value{Kind: Bool}
		return c, true
	}
	c.v = Value{Kind: Text, Text: rest}
	if !excel {
		return c, !strings.ContainsAny(rest, calcPattern)
	}
	if equality && strings.ContainsAny(rest, "*?~") {
		c.pattern = []rune(strings.ToLower(rest))
	}
	return c, true
}

// typedNumber returns the number the text s types, in decimal digits: the
// names of infinity and of what is no number stay texts.
func typedNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.Trim(s, "0123456789+-.eE") != "" || !strings.ContainsAny(s, "0123456789") {
		return 0, false
	}
	n, err := strconv.ParseFloat(s, 64)
	return n, err == nil && !math.IsInf(n, 0)
}

// match reports whether v, the value of a cell, answers c. An order compares
// values of one kind alone; what "=" passes over "<>" takes.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/O12_templates/
//     ShiftSchedule_TP10192013.xltx holds the number of the texts of a row for
//     each of its 42 COUNTIF(…,"*"), as Excel saved it.
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx holds 1 for
//     COUNTIF(AA7:AA13, 1/0), a cell of #DIV/0! among the seven.
//   - probe, xlsx: LibreOffice 26.8.3.1 counts, among apple, Apple, apples,
//     pear, an empty cell, an empty text, x*y, the text 10, the number 10,
//     TRUE, b?, ~t, =eq, 20 and -3: two for "apple", 13 for "<>apple", two for
//     "" and "=", 13 for "<>", two for ">=10", the numbers, and both 10 for
//     "=10", but the number alone for a criterion that is a number.
func (c *criterion) match(e *formulaEval, v Value) bool {
	switch c.op {
	case "=":
		return c.equal(e, v)
	case "<>":
		return !c.equal(e, v)
	}
	return v.Kind == c.v.Kind && e.compare(c.op, v, c.v).v.Number != 0
}

// equal reports whether v is what c names.
func (c *criterion) equal(e *formulaEval, v Value) bool {
	switch {
	case c.blank:
		return v.Kind == Empty || v.Kind == Text && v.Text == ""
	case c.pattern != nil:
		return v.Kind == Text && e.like(v.Text, c.pattern)
	case v.Kind == Error || c.v.Kind == Error:
		return v.Kind == c.v.Kind && v.Text == c.v.Text
	case v.Kind == Text && c.v.Kind == Number:
		n, ok := typedNumber(v.Text)
		return ok && c.typed && n == c.v.Number
	}
	return v.Kind == c.v.Kind && e.compare("=", v, c.v).v.Number != 0
}

// like reports whether the whole of s matches pattern, in lower case: "?" one
// character, "*" any number of them, and "~" before one of the three the
// character itself.
func (e *formulaEval) like(s string, pattern []rune) bool {
	e.worked(len(s))
	return e.matches([]rune(strings.ToLower(s)), pattern)
}

// matches is like for a text in, in lower case.
func (e *formulaEval) matches(in, pattern []rune) bool {
	// star is the place in pattern after the last "*" met, -1 for none, and
	// from the character it is tried from.
	i, j, star, from := 0, 0, -1, 0
	for i < len(in) {
		if e.matched++; e.matched&0xffff == 0 && e.err == nil {
			// A long text in many cells takes longer than a walk of the
			// cells, which checks the context between them.
			e.err = e.ctx.Err()
		}
		if e.err != nil {
			return false
		}
		if j < len(pattern) && pattern[j] == '*' {
			if j++; j == len(pattern) {
				return true
			}
			star, from = j, i
			continue
		}
		if j < len(pattern) {
			c, width, any := pattern[j], 1, pattern[j] == '?'
			if c == '~' && j+1 < len(pattern) && strings.ContainsRune("*?~", pattern[j+1]) {
				c, width = pattern[j+1], 2
			}
			if any || c == in[i] {
				i, j = i+1, j+width
				continue
			}
		}
		if star < 0 {
			return false
		}
		from++
		i, j = from, star
	}
	for j < len(pattern) && pattern[j] == '*' {
		j++
	}
	return j == len(pattern)
}

// conditionalFunctions are the functions that count or sum the cells that
// answer criteria (ECMA-376 Part 1, 18.17.7; the functions of the same
// names in ODF 1.3 Part 4),
// and the index of the argument their first range and criterion take.
var conditionalFunctions = map[string]int{
	"COUNTIF": 0, "SUMIF": 0, "AVERAGEIF": 0,
	"MAXIFS": 1, "MINIFS": 1,
	"COUNTIFS": 0, "SUMIFS": 1, "AVERAGEIFS": 1, //nolint:misspell // the function's name
}

// condition is a range with the criterion its cells are to answer.
type condition struct {
	in *frange
	criterion
}

// conditionalFunction computes the function fn of [conditionalFunctions] of
// args; false for arguments it does not read. SUMIF and AVERAGEIF add the
// cells of their third argument from its first cell on, in the shape of the
// range they test; the ranges of the others all have one shape.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/tdf134234.ods holds #VALUE! for
//     SUMIFS(D;C;A1;B;"B"), 9,890 rows each: LibreOffice computes 3.
//   - probe, xlsx: LibreOffice 26.8.3.1 adds the same cells for
//     SUMIF(A1:A15,"apple",B1) as for a third argument of B1:B15, and
//     computes #DIV/0! for AVERAGEIF of no cell.
func (p *fparser) conditionalFunction(fn string, args []fval) (fval, bool) {
	first := conditionalFunctions[fn]
	several := strings.HasSuffix(fn, "S")
	var of *frange
	switch {
	case several && (len(args) <= first || (len(args)-first)%2 != 0):
		return fval{}, false
	case !several && (len(args) < 2 || len(args) > 3 || fn == "COUNTIF" && len(args) > 2):
		return fval{}, false
	}
	place := func(v fval) *frange {
		if at, ok := v.ref(); ok {
			return &at
		}
		return nil
	}
	var conds []condition
	for i := first; i+1 < len(args) && (several || i == 0); i += 2 {
		in := place(args[i])
		if in == nil || args[i+1].multiple() {
			return fval{}, false
		}
		c, ok := readCriterion(args[i+1].v, p.e.doc.ExcelRules)
		if !ok {
			return fval{}, false
		}
		conds = append(conds, condition{in, c})
	}
	rows, columns := conds[0].in.size()
	switch {
	case first == 1:
		if of = place(args[0]); of == nil {
			return fval{}, false
		}
	case len(args) == 3 && !several:
		at := place(args[2])
		if at == nil {
			return fval{}, false
		}
		at.rg.LastRow, at.rg.LastColumn = min(at.rg.FirstRow+rows, maxRows)-1, min(at.rg.FirstColumn+columns, maxColumns)-1
		of = at
	case !strings.HasPrefix(fn, "COUNT"):
		of = conds[0].in
	}
	if several {
		all := []*frange{of}
		for _, c := range conds {
			all = append(all, c.in)
		}
		for _, r := range all {
			if r == nil {
				continue
			}
			if h, w := r.size(); h != rows || w != columns {
				return fval{v: Value{Kind: Error, Text: errValue}}, true
			}
		}
	}
	by, index := p.lookup(conds)
	if p.e.deep != nil || p.e.err != nil {
		return fval{}, false
	}
	if of == nil {
		var n float64
		ok := true
		if index == nil {
			n, ok = p.countAnswering(conds, float64(rows)*float64(columns))
		} else {
			p.e.eachIndexed(index, by.v, func(r, c int) bool {
				if p.answers(conds, r, c) {
					n++
				}
				return p.e.deep == nil
			})
		}
		return fval{v: Value{Kind: Number, Number: n}}, ok && p.e.deep == nil && p.e.err == nil
	}
	var l numberList
	defer p.e.free(&l)
	// add takes v, the value of the cell of the range to add at r and c.
	add := func(v fval, r, c int) bool {
		if v.v.Kind != Number && v.v.Kind != Error || !p.answers(conds, r, c) {
			return p.e.deep == nil
		}
		if v.v.Kind == Error {
			l.failed = &v.v
			return false
		}
		if l.format == "" {
			l.format = v.format
		}
		return p.e.add(&l, v.v.Number, 1)
	}
	if index != nil {
		p.e.eachIndexed(index, by.v, func(r, c int) bool {
			v := p.e.cellIn(of, r, c, p.depth)
			return p.e.deep == nil && add(v, r, c)
		})
	} else {
		p.e.eachCell(of, p.depth, func(v fval) bool {
			return add(v, v.row-1-of.rg.FirstRow, v.col-1-of.rg.FirstColumn)
		})
	}
	switch {
	case p.e.deep != nil || p.e.err != nil:
		return fval{}, false
	case l.failed != nil:
		return fval{v: *l.failed}, true
	case strings.HasPrefix(fn, "M"):
		return p.e.aggregate(fn[:3], &l), true
	case !strings.HasPrefix(fn, "AVERAGE"):
		return fval{v: Value{Kind: Number, Number: p.e.sum(&l)}, format: l.format}, true
	case len(l.nums) == 0:
		return fval{v: Value{Kind: Error, Text: errDiv0}}, true
	}
	return fval{v: Value{Kind: Number, Number: p.e.sum(&l) / float64(len(l.nums))}, format: l.format}, true
}

// size returns the rows and the columns of r.
func (r *frange) size() (rows, columns int) {
	return r.rg.LastRow - r.rg.FirstRow + 1, r.rg.LastColumn - r.rg.FirstColumn + 1
}

// answers reports whether the cells at the row r and the column c of the
// ranges of conds answer them all.
func (p *fparser) answers(conds []condition, r, c int) bool {
	for i := range conds {
		if !p.e.live() {
			return false
		}
		v := p.e.cellIn(conds[i].in, r, c, p.depth)
		if p.e.deep != nil || !conds[i].match(p.e, v.v) {
			return false
		}
	}
	return true
}

// countAnswering counts the places of the ranges of conds, cells of them,
// where every one is answered. It walks the cells that hold something: those
// of a criterion an empty cell does not answer, or, when an empty cell answers
// them all, those that fail one, each counted by the first it fails.
func (p *fparser) countAnswering(conds []condition, cells float64) (float64, bool) {
	n := 0.0
	for i := range conds {
		if conds[i].match(p.e, Value{}) {
			continue
		}
		in := conds[i].in
		p.e.eachCell(in, p.depth, func(v fval) bool {
			if conds[i].match(p.e, v.v) && p.answers(conds, v.row-1-in.rg.FirstRow, v.col-1-in.rg.FirstColumn) {
				n++
			}
			return p.e.deep == nil
		})
		return n, p.e.deep == nil && p.e.err == nil
	}
	for i := range conds {
		in := conds[i].in
		p.e.eachCell(in, p.depth, func(v fval) bool {
			if !conds[i].match(p.e, v.v) && p.answers(conds[:i], v.row-1-in.rg.FirstRow, v.col-1-in.rg.FirstColumn) {
				n++
			}
			return p.e.deep == nil
		})
		if p.e.deep != nil || p.e.err != nil {
			return 0, false
		}
	}
	return cells - n, true
}

// cellIn returns the value of the cell at the row r and the column c of rg.
// When that cell is too deep ([formulaEval.deep]), the formula being evaluated
// is marked as reading the range, whose cells are then evaluated together.
func (e *formulaEval) cellIn(rg *frange, r, c, depth int) fval {
	by := len(e.path) - 1
	v := e.cellValue(rg.sheet, rg.rg.FirstRow+r, rg.rg.FirstColumn+c, depth)
	if e.deep != nil && by >= 0 && e.grid(rg.sheet) != nil {
		e.path[by].rg, e.path[by].row, e.path[by].col = rg, sort.SearchInts(e.grid(rg.sheet).rowOrder, rg.rg.FirstRow), 0
	}
	return v
}
