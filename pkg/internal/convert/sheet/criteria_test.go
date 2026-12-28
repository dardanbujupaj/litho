package sheet

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// criteriaDoc is a sheet whose column A holds keys of every kind and B the
// powers of two, so that a sum tells the rows it adds.
func criteriaDoc() *Document {
	text := func(s string) Value { return Value{Kind: Text, Text: s} }
	keys := []Value{text("apple"), text("Apple"), text("apples"), text("pear"), {}, text("x*y"), text("10"), num(10), {Kind: Bool, Number: 1}, text("b?"), text("=eq"), num(20), num(-3), {Kind: Error, Text: "#N/A"}}
	sh := &Sheet{Name: "S"}
	for i, k := range keys {
		sh.Rows = append(sh.Rows, Row{Index: i, Cells: []Cell{{Column: 0, Value: k}, {Column: 1, Value: num(float64(int(1) << i))}, {Column: 2, Value: num(float64(i % 3))}}})
	}
	sh.Rows[0].Cells = append(sh.Rows[0].Cells, Cell{Column: 6, Value: num(1)}, Cell{Column: 7, Value: num(2)})
	return newDoc(sh)
}

// computed returns the value of formula in doc, as a cell shows it, "refused"
// for one that is not computed.
func computed(e *formulaEval, formula string) string {
	v, ok := e.evalAt(formula, 0, 50, 50, 0, 0)
	if !ok {
		return "refused"
	}
	return textOfValue(v.v)
}

// TestFormula_Criteria locks what the conditional functions and SUMPRODUCT
// compute, by Excel's rules and, where it differs, by Calc's.
func TestFormula_Criteria(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ formula, excel, calc string }{
		{`SUMIF(A1:A14,"apple",B1:B14)`, "3", ""},
		{`SUMIF(A1:A14,"app*",B1:B14)`, "7", "refused"},
		{`SUMIF(A1:A14,"?PPLE",B1:B14)`, "3", "refused"},
		{`SUMIF(A1:A14,"*p*r",B1:B14)`, "8", "refused"},
		{`SUMIF(A1:A14,"x~*y",B1:B14)`, "32", "refused"},
		{`SUMIF(A1:A14,"*~?",B1:B14)`, "512", "refused"},
		{`SUMIF(A1:A14,10,B1:B14)`, "192", "128"},
		{`SUMIF(A1:A14,"10",B1:B14)`, "192", ""},
		{`SUMIF(A1:A14,">5",B1:B14)`, "2176", ""},
		{`SUMIF(A1:A14,"<>10",B1:B14)`, "16191", ""},
		{`SUMIF(A1:A14,"=",B1:B14)`, "16", ""},
		{`SUMIF(A1:A14,"",B1:B14)`, "16", ""},
		{`SUMIF(A1:A14,"<>",B1:B14)`, "16367", ""},
		{`SUMIF(A1:A14,E40,B1:B14)`, "0", ""},
		{`SUMIF(A1:A14,TRUE,B1:B14)`, "256", ""},
		{`SUMIF(A1:A14,"true",B1:B14)`, "256", ""},
		{`SUMIF(A1:A14,"==eq",B1:B14)`, "1024", ""},
		{`SUMIF(A1:A14,NA_,B1:B14)`, "refused", ""},
		{`SUMIF(A1:A14,"apple",B2)`, "6", ""},
		{`SUMIF(B1:B14,">1000")`, "15360", ""},
		{`SUMIF(A1:A14,"1/2/2020",B1:B14)`, "refused", ""},
		{`SUMIF(A1:A14,"10%",B1:B14)`, "refused", ""},
		{`SUMIF(A1:A14,">",B1:B14)`, "refused", ""},
		{`SUMIF(B1:B14,1,A1:A14)`, "0", ""},
		{`SUMIF(B1:B14,8192,A1:A14)`, "#N/A", ""},
		{`SUMIF("a","a",B1:B14)`, "refused", ""},
		{`COUNTIF(A1:A14,"apple")`, "2", ""},
		{`COUNTIF(A1:A14,"<>apple")`, "12", ""},
		{`COUNTIF(A:A,"<>apple")`, "1048574", ""},
		{`COUNTIF(A1:A20,"")`, "7", ""},
		{`COUNTIF(A1:A14,"*")`, "8", "refused"},
		{`COUNTIF(A1:A14,#N/A)`, "1", ""},
		{`COUNTIFS(A1:A14,"<>pear",B1:B14,"<>1")`, "12", ""},
		{`COUNTIFS(A1:A14,"<>pear",B1:B14,"<>8")`, "13", ""},
		{`COUNTIFS(A1:A20,"<>pear",B1:B20,"<>1",C1:C20,"<>2")`, "14", ""},
		{`COUNTIFS(A1:A14,"apple",B1:B14,">1")`, "1", ""},
		{`COUNTIFS(A1:A14,"apple",B1:B13,">1")`, "#VALUE!", ""},
		{`COUNTIFS(A1:A14,"apple",B1:B14)`, "refused", ""},
		{`SUMIFS(B1:B14,A1:A14,"apple",B1:B14,">1")`, "2", ""},
		{`SUMIFS(B1:B14,A1:A14,"zzz")`, "0", ""},
		{`AVERAGEIF(A1:A14,"apple",B1:B14)`, "1.5", ""},
		{`AVERAGEIF(A1:A14,"zzz",B1:B14)`, "#DIV/0!", ""},
		{`AVERAGEIFS(B1:B14,A1:A14,"apple",B1:B14,">1")`, "2", ""},
		{`SUMPRODUCT(--(A1:A13="apple"),B1:B13)`, "3", ""},
		{`SUMPRODUCT((A1:A13="apple"),B1:B13)`, "0", "3"},
		{`SUMPRODUCT((A1:A13="apple")*(B1:B13>1)*B1:B13)`, "2", ""},
		{`SUMPRODUCT(A1:A13,B1:B13)`, "29952", "30208"},
		{`SUMPRODUCT(A1:A14,B1:B14)`, "#N/A", ""},
		{`SUMPRODUCT(B1:B3)`, "7", ""},
		{`SUMPRODUCT(B1:B3,B1:B2)`, "#VALUE!", ""},
		{`SUMPRODUCT(B1:B3*B1:B2)`, "refused", ""},
		{`SUMPRODUCT(B1:B3*G1:H1)`, "21", ""},
		{`SUMPRODUCT(2,3)`, "6", ""},
		{`SUMPRODUCT(A1,3)`, "#VALUE!", "0"},
		{`SUMPRODUCT(--(A1:A20=""))`, "#N/A", ""},
		{`SUMPRODUCT(--(C1:C20=""))`, "6", ""},
		{`SUMPRODUCT(--(C:C=""))`, "1048562", ""},
		{`SUMPRODUCT(ABS(B1:B3-3))`, "4", ""},
		{`SUMPRODUCT(B1:B3*SUM(B1:B2))`, "21", ""},
		{`SUMPRODUCT(1/COUNTIF(C1:C12,C1:C12))`, "3", ""},
		{`SUMPRODUCT(IF(B1:B3>1,1,0))`, "refused", "2"},
		{`SUMPRODUCT(1:1048576*1)`, "#VALUE!", ""},
		{`SUMPRODUCT(TRANSPOSE(A:B)*1)`, "refused", ""},
	} {
		for _, excel := range []bool{true, false} {
			doc := criteriaDoc()
			doc.ExcelRules = excel
			want := tc.excel
			if !excel && tc.calc != "" {
				want = tc.calc
			}
			if got := computed(newFormulaEval(t.Context(), doc), tc.formula); got != want {
				t.Errorf("%s, Excel's rules %v: %s, want %s", tc.formula, excel, got, want)
			}
		}
	}
}

// TestFormula_CriteriaIndex checks that a function whose criteria are looked
// up in an index, from the second one over a range on, computes what a walk of
// the range does.
func TestFormula_CriteriaIndex(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	sh := &Sheet{Name: "S"}
	for i := range 400 {
		k := []Value{num(float64(r.IntN(6))), {Kind: Text, Text: fmt.Sprint(r.IntN(6))}, {Kind: Text, Text: string(rune('a' + r.IntN(4)))}, {Kind: Text, Text: string(rune('A' + r.IntN(4)))}, {}, num(3 + 1e-15), {Kind: Bool, Number: 1}}[r.IntN(7)]
		sh.Rows = append(sh.Rows, Row{Index: i, Cells: []Cell{{Column: 0, Value: k}, {Column: 1, Value: num(float64(r.IntN(100)))}}})
	}
	doc := newDoc(sh)
	doc.ExcelRules = true
	e := newFormulaEval(t.Context(), doc)
	for range 2 {
		for _, c := range []string{`3`, `"3"`, `0`, `"a"`, `"B"`, `TRUE`, `"zz"`, `"<>a"`, `99`, `3.5`} {
			for _, f := range []string{`COUNTIF(A1:A400,#)`, `SUMIF(A1:A400,#,B1:B400)`, `AVERAGEIF(A1:A400,#,B1:B400)`, `SUMIFS(B1:B400,B1:B400,">50",A1:A400,#)`, `COUNTIFS(A1:A400,#,B1:B400,">50")`} {
				f = strings.ReplaceAll(f, "#", c)
				if got, want := computed(e, f), computed(newFormulaEval(t.Context(), doc), f); got != want {
					t.Errorf("%s: %s with the index, %s without", f, got, want)
				}
			}
		}
	}
	if x := e.indexes[frange{rg: Range{LastRow: 399}}]; x == nil || len(x.cells) == 0 {
		t.Error("the range has no index")
	}
}

// TestFormula_CriteriaOverChains checks the functions over cells of formulas
// that each read the one before, which are evaluated from a list and not from
// the stack.
func TestFormula_CriteriaOverChains(t *testing.T) {
	t.Parallel()
	const n = 3000
	sh := formulaColumn("S", n, func(r int) string {
		if r == 0 {
			return "1"
		}
		return fmt.Sprintf("A%d+1", r)
	})
	for i, f := range []string{fmt.Sprintf(`COUNTIF(A1:A%d,">10")`, n), fmt.Sprintf(`SUMIFS(A1:A%d,A1:A%d,"<4")`, n, n), fmt.Sprintf(`SUMPRODUCT((A1:A%d<4)*A1:A%d)`, n, n)} {
		sh.Rows[i].Cells = append(sh.Rows[i].Cells, Cell{Column: 1, Formula: f, NoResult: true})
	}
	doc := newDoc(sh)
	doc.ExcelRules = true
	e := newFormulaEval(t.Context(), doc)
	for i, want := range []float64{n - 10, 6, 6} {
		if v, ok := e.compute([3]int{0, i, 1}); !ok || v.v.Number != want {
			t.Errorf("formula %d: %v %v, want %v", i, v.v, ok, want)
		}
	}
}
