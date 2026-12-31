package sheet

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// arraysDoc holds 1 to 5 in A1:A5, texts in B1:B5, TRUE in C1, numbers in D1:E5
// and, in F1:F5, results one of which is an error.
func arraysDoc() *Document {
	s := &Sheet{Name: "S"}
	for i, text := range []string{"x", "y", "", "x", "z"} {
		n := float64(i + 1)
		cells := []Cell{numCell(0, n, nil)}
		if text != "" {
			cells = append(cells, textCell(1, text, nil))
		}
		if i == 0 {
			cells = append(cells, Cell{Column: 2, Value: Value{Kind: Bool, Number: 1}})
		}
		cells = append(cells, numCell(3, []float64{2, 3, 3, 5, 1}[i], nil), numCell(4, []float64{1, 2, 3, 1, 7}[i], nil))
		quotient := Cell{Column: 5, Value: Value{Kind: Error, Text: errDiv0}}
		if i != 2 {
			quotient = numCell(5, n/(n-3), nil)
		}
		s.Rows = append(s.Rows, Row{Index: i, Cells: append(cells, quotient)})
	}
	return newDoc(s)
}

// arrayFormula returns arraysDoc under Excel's rules with the array formula f in
// the cell G5.
func arrayFormula(f string) (*Document, [3]int) {
	doc := arraysDoc()
	doc.ExcelRules = true
	rows := doc.Sheets[0].Rows
	rows[4].Cells = append(rows[4].Cells, Cell{Column: 6, Formula: f, NoResult: true, Array: true})
	return doc, [3]int{0, 4, 6}
}

// TestFormula_ComputedArrays locks the functions over arrays: under Excel's
// rules and, where it differs, under Calc's. The results are those Excel stores
// in poi/xlsx spreadsheet/FormulaEvalTestData_Copy.xlsx for the same calls, or
// those of LibreOffice 26.8.3.1.
func TestFormula_ComputedArrays(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ formula, excel, calc string }{
		{`XOR(A1:A4)`, "FALSE", ""},
		{`XOR(TRUE,TRUE,TRUE)`, "TRUE", ""},
		{`XOR(B1:B5)`, "#VALUE!", ""},
		{`TYPE(A1:A2)`, "refused", ""},
		{`AVERAGEA(A1:C1,A2:B2)`, "0.8", ""},
		{`MINA(A1:B5)`, "0", ""},
		{`MAXA(B1:C5)`, "1", ""},
		{`VARPA(A1:B2)`, "0.6875", ""},
		{`MINA(1,"text")`, "#VALUE!", "0"},
		{`DEVSQ(A1:A5)`, "10", ""},
		{`AVEDEV(A1:A5)`, "1.2", ""},
		{`ROUND(GEOMEAN(A1:A5),6)`, "2.605171", ""},
		{`ROUND(HARMEAN(A1:A5),6)`, "2.189781", ""},
		{`GEOMEAN(0,1)`, "#NUM!", ""},
		{`PERCENTILE.EXC(A1:A5,0.3)`, "1.8", ""},
		{`PERCENTILE.EXC(A1:A5,0.1)`, "#NUM!", "refused"},
		{`QUARTILE.EXC(A1:A5,3)`, "4.5", ""},
		{`RANK.AVG(3,D1:D5)`, "2.5", ""},
		{`RANK.AVG(3,D1:D5,1)`, "3.5", ""},
		{`PERCENTRANK(A1:A5,3.7)`, "0.675", ""},
		{`PERCENTRANK.EXC(A1:A5,3.7)`, "0.616", "0.617"},
		{`PERCENTRANK(A1:A5,9)`, "#N/A", "#VALUE!"},
		{`SUMX2MY2(A1:A5,D1:D5)`, "7", ""},
		{`SUMX2PY2(A1:A5,D1:D5)`, "103", ""},
		{`SUMXMY2(A1:A5,D1:D5*1)`, "19", ""},
		{`SUMXMY2(A1:A5,D1:D4)`, "#N/A", "#VALUE!"},
		{`CORREL(A1:A5,A1:A5*2)`, "1", ""},
		{`RSQ(A1:A5,A1:A5*2)`, "1", ""},
		{`SLOPE(A1:A5*2+1,A1:A5)`, "2", ""},
		{`INTERCEPT(A1:A5*2+1,A1:A5)`, "1", ""},
		{`FORECAST(10,A1:A5*2+1,A1:A5)`, "21", ""},
		{`COVAR(A1:A5,A1:A5)`, "2", ""},
		{`COVARIANCE.S(A1:A5,A1:A5)`, "2.5", ""},
		{`ROUND(STEYX(A1:A5,D1:D5),6)`, "1.825742", ""},
		{`SLOPE(A1:A5,A1:A5*0)`, "#DIV/0!", ""},
		{`SUMPRODUCT(MMULT(D1:E2,TRANSPOSE(D1:E2)))`, "34", ""},
		{`SUMPRODUCT(MMULT(A1:B2,D1:D2))`, "#VALUE!", ""},
		{`SUMPRODUCT(FREQUENCY(A1:A5,D1:D5)*A1:A6)`, "16", ""},
		{`SUMPRODUCT(FREQUENCY(A1:A5,D1:D4)*D1:D5)`, "17", ""},
		{`SUMPRODUCT(LARGE(A1:A5,ROW(A1:A3)))`, "12", ""},
		{`LOOKUP(2,1/((A1:A5>2)*(D1:D5<4)),A1:A5)`, "5", ""},
		{`INDEX(A1:A5*2,3)`, "6", "refused"},
		{`SUMPRODUCT(--(LEN(B1:B5)>0),A1:A5)`, "12", ""},
		{`SUMPRODUCT((A1:A5>2)*(D1:E1>1))`, "3", ""},
		{`SUMPRODUCT(ISNUMBER(MATCH(A1:A5,D1:D5,0))*1)`, "4", ""},
		{`SUMPRODUCT(MAX((B1:B5="x")*A1:A5))`, "4", ""},
		{`SUMPRODUCT(IFERROR(A1:A5/(A1:A5-3),0))`, "4", ""},
		{`AGGREGATE(9,6,F1:F5)`, "4", ""},
		{`AGGREGATE(9,4,F1:F5)`, "#DIV/0!", ""},
		{`AGGREGATE(3,6,F1:F5)`, "4", ""},
		{`AGGREGATE(13,6,D1:D5)`, "3", ""},
		{`AGGREGATE(14,6,A1:A5/(D1:D5>2),1)`, "4", ""},
		{`AGGREGATE(15,6,F1:F5,2)`, "-0.5", ""},
		{`AGGREGATE(17,6,F1:F5,1)`, "-0.875", ""},
		{`AGGREGATE(9,6,A1:A5*2)`, "refused", ""},
		{`AGGREGATE(20,6,F1:F5)`, "#VALUE!", "Err:502"},
		{`SUBTOTAL(9,A1:A5*2)`, "refused", ""},
		{`SUM(1:2)`, "8.5", "9.5"},
		{`SUM(A1:C1)`, "1", "2"},
		{`AVEDEV(A1:C2)`, "0.5", "0.444444444444"},
		{`AND("1",1)`, "#VALUE!", "TRUE"},
		{`G9=FALSE`, "TRUE", "FALSE"},
	} {
		for _, excel := range []bool{true, false} {
			doc := arraysDoc()
			doc.ExcelRules = excel
			formula, want := tc.formula, tc.excel
			if !excel {
				formula = strings.ReplaceAll(formula, ",", ";")
				if tc.calc != "" {
					want = tc.calc
				}
			}
			e := newFormulaEval(t.Context(), doc)
			got := "refused"
			if v, ok := e.evalAt(formula, 0, 50, 50, 0, 0); ok {
				got = strings.Trim(shownValue(v.v), `"`)
			}
			if got != want {
				t.Errorf("%s, Excel's rules %v: %s, want %s", formula, excel, got, want)
			}
		}
	}
}

// TestFormula_ArrayConstants reads the constants of each format, their commas,
// semicolons and bars.
func TestFormula_ArrayConstants(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ excel, calc, want string }{
		{`SUM({1,2;3,4}*2)`, `SUM({1;2|3;4}*2)`, "20"},
		{`SUM({1,2}+{10;20})`, `SUM({1;2}+{10|20})`, "66"},
		{`SUM(LARGE(A1:A5,{1,2,3}))`, `SUM(LARGE(A1:A5;{1;2;3}))`, "12"},
		{`SUM(COUNTIF(B1:B5,{"x","y"}))`, `SUM(COUNTIF(B1:B5;{"x";"y"}))`, "3"},
		{`LOOKUP(2.5,{1,"x";2,"y";4,"z"})`, `LOOKUP(2.5;{1;"x"|2;"y"|4;"z"})`, "y"},
		{`VLOOKUP(2,{1,"x";2,"y"},2,FALSE)`, `VLOOKUP(2;{1;"x"|2;"y"};2;FALSE())`, "y"},
		{`MATCH(-2,{1,-2,+3},0)`, `MATCH(-2;{1;-2;+3};0)`, "2"},
		{`SUM(INDEX({1,2;3,4},0,2))`, `SUM(INDEX({1;2|3;4};0;2))`, "6"},
		{`COUNTA({1,"a",TRUE,#N/A})`, `COUNTA({1;"a";TRUE;#N/A})`, "4"},
		{`ROWS({1;2;3})&COLUMNS({1;2;3})`, `ROWS({1|2|3})&COLUMNS({1|2|3})`, "31"},
		{`SUM({1,2;3})`, `SUM({1;2|3})`, "refused"},
		{`SUM({1,A1})`, `SUM({1;A1})`, "refused"},
		{`SUM({1,2`, `SUM({1;2`, "refused"},
		{`SUM({})`, `SUM({})`, "refused"},
	} {
		for i, formula := range []string{tc.excel, tc.calc} {
			doc := arraysDoc()
			doc.ExcelRules = i == 0
			if got := computed(newFormulaEval(t.Context(), doc), formula); got != tc.want {
				t.Errorf("%s: %s, want %s", formula, got, tc.want)
			}
		}
	}
}

// TestFormula_ArrayFormulas gives the cell of an array formula its first result,
// and none where the others fill other cells.
func TestFormula_ArrayFormulas(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		formula        string
		spread, spills bool
		want           string
	}{
		{"SUM(IF(A1:A5>2,D1:D5,0))", false, false, "9"},
		{"MAX(IF(B1:B5=\"x\",A1:A5))", false, false, "4"},
		{"A2:A5*2", false, false, "4"},
		{"A2:A5*2", false, true, "refused"},
		{"A2:A5", false, true, "refused"},
		{"SUM(A2:A5*2)", false, true, "28"},
		{"A2:A5*2", true, false, "refused"},
		{"SUM(A2:A5)", true, false, "refused"},
	} {
		doc := arraysDoc()
		doc.ExcelRules = true
		rows := doc.Sheets[0].Rows
		rows[4].Cells = append(rows[4].Cells, Cell{Column: 7, Formula: tc.formula, NoResult: true, Array: true, Spread: tc.spread, Spills: tc.spills})
		v, ok := newFormulaEval(t.Context(), doc).compute([3]int{0, 4, 7})
		got := "refused"
		if ok {
			got = shownValue(v.v)
		}
		if got != tc.want {
			t.Errorf("%s, several cells %v, the cells it needs %v: %s, want %s", tc.formula, tc.spread, tc.spills, got, tc.want)
		}
	}
}

// TestFormula_ArraysReadOnce reads the cells of a range once for all the formulas
// that compute with it, and gives back what their arrays hold of the budget.
func TestFormula_ArraysReadOnce(t *testing.T) {
	t.Parallel()
	s := &Sheet{Name: "S"}
	for i := range 2000 {
		s.Rows = append(s.Rows, Row{Index: i, Cells: []Cell{numCell(0, float64(i%7), nil), numCell(1, 1, nil)}})
	}
	doc := newDoc(s)
	doc.ExcelRules = true
	ctx, budget, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	e := newFormulaEval(ctx, doc)
	start := budget.Held()
	for i := range 100 {
		formula := fmt.Sprintf("SUMPRODUCT((A1:A2000=%d)*B1:B2000)", i%7)
		if got := computed(e, formula); got != "286" && got != "285" {
			t.Fatalf("%s = %s", formula, got)
		}
	}
	if e.keptElements != 4000 {
		t.Errorf("%d elements kept of the 4000 of the two ranges", e.keptElements)
	}
	if e.arrayBytes != 0 {
		t.Errorf("the arrays still hold %d bytes", e.arrayBytes)
	}
	if e.release(); budget.Held() != start {
		t.Errorf("the conversion holds %d bytes, %d before the formulas", budget.Held(), start)
	}
}

// TestFormula_ArraysPastTheirBounds keeps the result the file holds for a
// formula that computes an array past [maxArrayElements], or a matrix product
// past [maxFormulaCells], and says why; one without a result is computed.
func TestFormula_ArraysPastTheirBounds(t *testing.T) {
	t.Parallel()
	doc := arraysDoc()
	doc.ExcelRules = true
	cells := []Cell{numCell(0, 1, nil)}
	formulas := []struct {
		formula, why string
		want         float64
	}{
		{"SUMPRODUCT(ABA1:ABC350000+1)", "it computes more than 1048576 elements of an array", 1_050_000},
		{"SUM(MMULT(A5001:PD5240+1,A5001:PD5420+1))", "it computes more than 10000000 products", 240 * 420 * 420},
	}
	for i, f := range formulas {
		for _, none := range []bool{false, true} {
			c := Cell{Column: 20 + len(cells), Formula: f.formula, NoResult: none, Array: true}
			if !none {
				c.Value = Value{Kind: Number, Number: float64(i)}
			}
			cells = append(cells, c)
		}
	}
	doc.Sheets[0].Rows = append(doc.Sheets[0].Rows, Row{Index: 349_999, Cells: cells})
	for i, f := range formulas {
		for k, want := range []float64{float64(i), f.want} {
			e := newFormulaEval(t.Context(), doc)
			v, ok := e.compute([3]int{0, 349_999, cells[1+2*i+k].Column})
			if v.v.Number != want || ok != (k == 1) || k == 0 && e.why != f.why {
				t.Errorf("%s, without a result %t: %v, computed %t, %q; want %v", f.formula, k == 1, v.v, ok, e.why, want)
			}
		}
	}
}

// TestFormula_ArraysWithinTheBudget stops at the memory a conversion may hold.
func TestFormula_ArraysWithinTheBudget(t *testing.T) {
	t.Parallel()
	doc := arraysDoc()
	doc.ExcelRules = true
	doc.Sheets[0].Rows = append(doc.Sheets[0].Rows, Row{Index: 99_999, Cells: []Cell{numCell(0, 1, nil)}})
	ctx, budget, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	e := newFormulaEval(ctx, doc)
	if got := computed(e, "SUMPRODUCT(A1:A100000*1)"); got != "refused" {
		t.Errorf("an array past the budget gives %s", got)
	}
	if budget.Err() == nil {
		t.Error("the conversion goes on past its budget")
	}
}

// TestFormula_NameReadAsAnArray gives a defined name the value of the place that
// reads it, whichever reads it first.
func TestFormula_NameReadAsAnArray(t *testing.T) {
	t.Parallel()
	doc := arraysDoc()
	doc.ExcelRules = true
	doc.Names = []DefinedName{{Name: "N", Sheet: -1, Formula: "ROW(S!$A$1:$A$5)"}}
	want := map[string]string{"N": "1", "N*2": "2", "SUMPRODUCT(N)": "15", "SUMPRODUCT(N*A1:A5)": "55"}
	for _, order := range [][]string{{"N", "SUMPRODUCT(N)", "N*2", "SUMPRODUCT(N*A1:A5)"}, {"SUMPRODUCT(N)", "N", "SUMPRODUCT(N*A1:A5)", "N*2"}} {
		e := newFormulaEval(t.Context(), doc)
		for _, formula := range order {
			if got := computed(e, formula); got != want[formula] {
				t.Errorf("%s of %v = %s, want %s", formula, order, got, want[formula])
			}
		}
	}
}

// TestFormula_EqualNumbersHaveNoVariance divides by the variance of numbers whose
// mean, 0.10000000000000002 or so, is not theirs.
func TestFormula_EqualNumbersHaveNoVariance(t *testing.T) {
	t.Parallel()
	for _, same := range []string{"0.1", "0.3", "1.1", "123.456"} {
		constant := "{" + same + "," + same + "," + same + "}"
		for formula, want := range map[string]string{
			"SLOPE({1,2,4},_)": "#DIV/0!", "INTERCEPT({1,2,4},_)": "#DIV/0!", "FORECAST(1,{1,2,4},_)": "#DIV/0!", "STEYX({1,2,4},_)": "#DIV/0!",
			"CORREL({1,2,4},_)": "#DIV/0!", "PEARSON(_,{1,2,4})": "#DIV/0!", "RSQ({1,2,4},_)": "#DIV/0!", "RSQ(_,{1,2,4})": "#DIV/0!",
			"SLOPE(_,{1,2,4})": "0", "STEYX(_,{1,2,4})": "0", "COVAR(_,{1,2,4})": "0", "INTERCEPT(_,{1,2,4})-" + same: "0",
		} {
			doc := arraysDoc()
			doc.ExcelRules = true
			if got := computed(newFormulaEval(t.Context(), doc), strings.ReplaceAll(formula, "_", constant)); got != want {
				t.Errorf("%s of %s = %s, want %s", formula, same, got, want)
			}
		}
	}
}

// TestFormula_ArrayOverSeveralCells leaves a formula that fills several cells to
// the warning.
func TestFormula_ArrayOverSeveralCells(t *testing.T) {
	t.Parallel()
	doc, _ := arrayFormula("SUM(A1:A5)")
	cells := doc.Sheets[0].Rows[4].Cells
	cells[len(cells)-1].Spread = true
	b := newBuilder(t.Context(), doc, nil, office.Options{})
	out := b.formulasOf(t, doc)
	if c := out.Sheets[0].Rows[4].Cells[len(cells)-1]; c.Value != (Value{}) {
		t.Errorf("the first cell shows %+v", c.Value)
	}
	if len(b.warnings) != 1 || !strings.Contains(b.warnings[0].Message, "(array formulas that fill several cells)") {
		t.Errorf("warnings %+v", b.warnings)
	}
}
