package sheet

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// heapOf returns how many bytes more than before it the heap holds at most while
// fn runs.
func heapOf(fn func()) uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	base, stop, most := m.HeapAlloc, make(chan struct{}), make(chan uint64)
	go func() {
		peak := uint64(0)
		for {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			peak = max(peak, max(m.HeapAlloc, base)-base)
			select {
			case <-stop:
				most <- peak
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	fn()
	close(stop)
	return <-most
}

// TestFormula_MemoryWithinTheBudget holds no more than the conversion may for the
// texts and the lists a formula makes, which are counted before they are made. It
// measures the heap, so it does not run beside the others.
func TestFormula_MemoryWithinTheBudget(t *testing.T) {
	const limit = 8 << 20
	numbers := "{1" + strings.Repeat(",1", 4000) + "}"
	for _, tc := range []struct {
		formula string
		// computed is whether the formula fits.
		computed bool
	}{
		{`SUMPRODUCT(LEN(ROW(1:10000)&REPT("x",20000)))`, false},
		{`SUM(LEN(REPT("x",ROW(1:20000))))`, false},
		{`ROWS(TRANSPOSE(REPT("x",ROW(1:20000))))`, false},
		{`CONCATENATE(` + strings.Repeat(`REPT("x",30000+ROW()),`, 370) + `"")`, false},
		{`SUM((R1:AG1048576=0)*1)`, true},
		{`SUMSQ(--(R1:AG1048576=0))`, true},
		{`SUM(FREQUENCY(--(R1:AG1048576=0),1))`, true},
		{`MEDIAN(--(R1:AG1048576=0))`, false},
		{`LARGE(--(R1:AG1048576=0),1)`, false},
		{`MODE(--(R1:AG1048576=0))`, false},
		{`NPV(0,--(R1:AG1048576=0))`, false},
		{`SUM(` + strings.Repeat("N,", 300) + `1)`, false},
	} {
		name := tc.formula[:min(len(tc.formula), 50)]
		doc, at := arrayFormula(tc.formula)
		doc.Names = []DefinedName{{Name: "N", Sheet: -1, Formula: numbers}}
		ctx, budget, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: limit})
		ok := false
		heap := heapOf(func() { _, ok = newFormulaEval(ctx, doc).compute(at) })
		if ok != tc.computed || (budget.Err() == nil) != tc.computed {
			t.Errorf("%s: computed %v, the budget says %v", name, ok, budget.Err())
		}
		// The collector lets the heap double before it runs.
		if heap > 4*limit {
			t.Errorf("%s: the heap holds %d MiB more, the conversion may hold %d", name, heap>>20, limit>>20)
		}
		done()
	}
}

// TestFormula_MemoryGivenBack gives back what a formula held once it is computed,
// and keeps no text in the memory of the next arrays.
func TestFormula_MemoryGivenBack(t *testing.T) {
	t.Parallel()
	doc := arraysDoc()
	doc.ExcelRules = true
	ctx, budget, done := limits.WithBudget(t.Context(), models.Limits{})
	defer done()
	e := newFormulaEval(ctx, doc)
	start := budget.Held()
	for formula, least := range map[string]int64{
		`SUMPRODUCT(LEN(ROW(1:100)&REPT("x",20000)))`:                        100 * 20_000,
		`LEN(CONCATENATE(REPT("x",9000),REPT("y",9000),REPT("z",9000)))`:     27_000,
		`SUM({1` + strings.Repeat(",1", 999) + `})`:                          1000 * arrayValueCost,
		`SUMPRODUCT(SUM(ROW(1:5000)*1))`:                                     2*5000*arrayValueCost + 5000*8,
		`SUMPRODUCT(FREQUENCY(ROW(1:5000)*1,ROW(1:5000)*1))`:                 3 * 5000 * arrayValueCost,
		`SLOPE(ROW(1:5000)*1,ROW(1:5000)*2)`:                                 2*5000*arrayValueCost + 2*5000*8,
		`SUMPRODUCT(AGGREGATE(14,6,ROW(1:5000)*1,ROW(1:3)))`:                 5000*arrayValueCost + 5000*8,
		`SUMPRODUCT(LEN(TRANSPOSE(ROW(1:100)&REPT("x",20000))))`:             2 * 100 * 20_000,
		`SUMPRODUCT(LEN(INDEX((ROW(1:100)&REPT("x",20000))&{"a","b"},0,2)))`: 3 * 100 * 20_000,
	} {
		if got := computed(e, formula); got == "refused" {
			t.Errorf("%s: %s", formula, got)
		}
		for _, spare := range e.spares {
			for _, v := range spare[:cap(spare)] {
				if v != (Value{}) {
					t.Fatalf("%s: %+v stays in the memory of the next arrays", formula, v)
				}
			}
		}
		if e.release(); budget.Held() != start || e.arrayBytes != 0 {
			t.Errorf("%s: the conversion holds %d bytes, %d before", formula, budget.Held(), start)
		}
		ctx, own, done := limits.WithBudget(t.Context(), models.Limits{})
		computed(newFormulaEval(ctx, doc), formula)
		if own.Peak() < least {
			t.Errorf("%s: %d bytes counted, it holds %d", formula, own.Peak(), least)
		}
		done()
	}
}

// TestFormula_RepeatedRows counts the rows past the last a sheet uses, which an
// array holds once, as many times as they come.
func TestFormula_RepeatedRows(t *testing.T) {
	t.Parallel()
	// The array is 1 five times, then 3 fifteen times.
	const array = "((A1:A20=0)*2+1)"
	for _, tc := range []struct{ formula, want string }{
		{"SUM(_)", "50"}, {"COUNT(_)", "20"}, {"COUNTA(_)", "20"}, {"AVERAGE(_)", "2.5"}, {"SUMSQ(_)", "140"},
		{"MIN(_)", "1"}, {"MAX(_)", "3"}, {"PRODUCT(_)", "14348907"}, {"MEDIAN(_)", "3"}, {"MODE(_)", "3"},
		{"DEVSQ(_)", "15"}, {"AVEDEV(_)", "0.75"}, {"ROUND(VAR(_),9)", "0.789473684"}, {"VARP(_)", "0.75"},
		{"ROUND(GEOMEAN(_),9)", "2.279507057"}, {"HARMEAN(_)", "2"}, {"AVERAGEA(_)", "2.5"}, {"LCM(_)", "3"},
		{"LARGE(_,15)", "3"}, {"LARGE(_,16)", "1"}, {"SMALL(_,6)", "3"}, {"NPV(0,_)", "50"},
		{"INDEX(FREQUENCY(_,{2}),1)", "5"}, {"INDEX(FREQUENCY(_,{2}),2)", "15"}, {"SUM(FREQUENCY({1,2},_))", "2"},
		{"XOR(A1:A20=0)", "TRUE"}, {"XOR(A1:A19=0)", "FALSE"}, {"MODE({2,2,5,5,3})", "2"}, {"MODE({5,1,1,1,5,5})", "5"},
	} {
		doc, at := arrayFormula(strings.ReplaceAll(tc.formula, "_", array))
		got := "refused"
		if strings.HasPrefix(tc.formula, "XOR") {
			doc, at = arrayFormula(tc.formula)
		}
		if v, ok := newFormulaEval(t.Context(), doc).compute(at); ok {
			got = shownValue(v.v)
		}
		if got != tc.want {
			t.Errorf("%s = %s, want %s", tc.formula, got, tc.want)
		}
	}
}

// TestFormula_StepsOfArrays counts the elements a formula writes, and the tables it
// looks through, so that it stops soon after the conversion's context ends.
func TestFormula_StepsOfArrays(t *testing.T) {
	t.Parallel()
	const n = 100_000
	doc := arraysDoc()
	doc.ExcelRules = true
	for i := range n {
		doc.Tables = append(doc.Tables, Table{Name: fmt.Sprint("T", i), Area: Range{FirstRow: 100, LastRow: 101}, Columns: []string{"a"}})
	}
	doc.Tables = append(doc.Tables, Table{Name: "Z", Area: Range{LastRow: 99, LastColumn: 99}, Columns: []string{"a"}})
	for formula, least := range map[string]int{
		"ROWS(ROW(1:100000))":                n,
		"ROWS(TRANSPOSE(ROW(1:100000)))":     2 * n,
		"ROWS(INDEX(ROW(1:100000),0,1))":     2 * n,
		"SUMPRODUCT(MMULT(ROW(1:100000),1))": 2 * n,
		"ROWS([a])":                          n,
	} {
		e := newFormulaEval(t.Context(), doc)
		if v, ok := e.evalAt("SUMPRODUCT("+formula+")", 0, 50, 50, 0, 0); !ok || e.steps < least {
			t.Errorf("%s = %s in %d steps, want %d at least", formula, shownValue(v.v), e.steps, least)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if e := newFormulaEval(ctx, doc); computed(e, "SUMPRODUCT("+formula+")") != "refused" || e.steps > n/2 {
			t.Errorf("%s goes on for %d steps after the end of the context", formula, e.steps)
		}
	}
	// AGGREGATE sorts its array once for all the places asked.
	e := newFormulaEval(t.Context(), doc)
	if got := computed(e, "SUMPRODUCT(AGGREGATE(14,6,ROW(1:20000)*1,ROW(1:2000)))"); got != "38001000" || e.steps > 10*n {
		t.Errorf("AGGREGATE = %s in %d steps", got, e.steps)
	}
}

// TestConvert_RulesGiveTheirArraysBack holds the arrays the formulas of the rules of
// a sheet read no longer than its pages.
func TestConvert_RulesGiveTheirArraysBack(t *testing.T) {
	t.Parallel()
	held := func(rule string) int64 {
		doc := newDoc(&Sheet{Name: "S"})
		doc.Sheets = nil
		doc.ExcelRules = true
		for i := range 3 {
			s := &Sheet{Name: fmt.Sprint("S", i), Rows: []Row{{Index: 0, Cells: []Cell{numCell(0, 1, nil), numCell(1, 1, nil)}}}}
			s.Rows = append(s.Rows, Row{Index: 99_999, Hidden: true, Cells: []Cell{numCell(5, 1, nil)}})
			s.Page.PrintAreas = []Range{{LastRow: 1, LastColumn: 1}}
			s.Conditional = []Conditional{{Ranges: []Range{{LastRow: 0, LastColumn: 1}}, Rules: []Rule{{Kind: RuleExpression, Formula: rule, Style: &Style{}}}}}
			doc.Sheets = append(doc.Sheets, s)
		}
		ctx, budget, done := limits.WithBudget(t.Context(), models.Limits{})
		defer done()
		if _, err := Convert(ctx, doc, committedFonts(t), office.Options{}); err != nil {
			t.Fatal(err)
		}
		return budget.Held()
	}
	if none, arrays := held("TRUE"), held("SUMPRODUCT(($A$1:$A$100000=1)*1)>0"); arrays > none+1<<20 {
		t.Errorf("the conversion holds %d bytes, %d without the arrays", arrays, none)
	}
}
