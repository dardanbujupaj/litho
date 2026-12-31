package sheet

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// functionsDoc returns a document of one sheet that holds the values the
// formulas of [functionCases] read, and formulas in column H from row 101 on.
func functionsDoc(formulas ...string) *Document {
	boolCell := func(col int) Cell { return Cell{Column: col, Value: Value{Kind: Bool, Number: 1}} }
	s := &Sheet{Name: "S"}
	for i, a := range []any{"apple", "Banana", " two  words ", "Ünï-code x", 12.5, -7.0, 0.0, 1234567.891, true, nil, "10", "cherry", "b*d", "😀z"} {
		row := Row{Index: i}
		switch v := a.(type) {
		case string:
			row.Cells = append(row.Cells, textCell(0, v, nil))
		case float64:
			row.Cells = append(row.Cells, numCell(0, v, nil))
		case bool:
			row.Cells = append(row.Cells, boolCell(0))
		}
		switch {
		case i < 5:
			row.Cells = append(row.Cells, numCell(1, []float64{1, 2, 2, 5, 9}[i], nil))
		case i < 7:
			row.Cells = append(row.Cells, textCell(1, []string{"k", "K2"}[i-5], nil))
		}
		if i < 7 {
			if name := []string{"one", "two", "deux", "five", "", "key", "key2"}[i]; name != "" {
				row.Cells = append(row.Cells, textCell(2, name, nil))
			}
			row.Cells = append(row.Cells, numCell(3, float64(i)+1.5, nil))
		}
		s.Rows = append(s.Rows, row)
	}
	for i, f := range formulas {
		s.Rows = append(s.Rows, Row{Index: 100 + i, Cells: []Cell{{Column: 7, Formula: f, NoResult: true}}})
	}
	return newDoc(s)
}

// shownValue writes a result for the tables of the tests: a number on 12
// digits, a text between quotes.
func shownValue(v Value) string {
	switch v.Kind {
	case Number:
		return strconv.FormatFloat(v.Number+0, 'g', 12, 64)
	case Bool:
		return map[bool]string{true: "TRUE", false: "FALSE"}[v.Number != 0]
	case Text:
		return strconv.Quote(v.Text)
	case Empty:
		return "empty"
	case Error:
	}
	return v.Text
}

// computedFunctions returns the results of the formulas in column H of doc.
func computedFunctions(t *testing.T, doc *Document) []string {
	t.Helper()
	out := newBuilder(context.Background(), doc, nil, office.Options{PrintDate: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)}).formulasOf(t, doc)
	var got []string
	for _, row := range out.Sheets[0].Rows {
		for _, c := range row.Cells {
			if c.Column == 7 {
				got = append(got, shownValue(c.Value))
			}
		}
	}
	return got
}

// functionCases are formulas over the cells of [functionsDoc], each with its
// result by the rules of Calc and by those of Excel, "" for the same; empty is
// a formula not computed, or whose result is an empty cell.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes the results of Calc, but for
//     the patterns it reads by a setting, which litho does not compute.
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx, saved by Excel, holds
//     the results of each function by its rules.
var functionCases = []struct{ formula, calc, excel string }{
	{`"a"&0.00001`, `"a0.00001"`, ``},
	{`"a"&0.0000000001`, `"a0.0000000001"`, ``},
	{`"a"&123456789012345678`, `"a1.23456789012346E+017"`, `"a123456789012346000"`},
	{`"a"&1E+20`, `"a1E+020"`, `"a100000000000000000000"`},
	{`"a"&1E+21`, `"a1E+021"`, `"a1E+21"`},
	{`"a"&(1/3)`, `"a0.333333333333333"`, ``},
	{`"a"&(1/3000)`, `"a0.000333333333333333"`, ``},
	{`"a"&TRUE`, `"a1"`, `"aTRUE"`},
	{`LEN(A14)`, `2`, `3`},
	{`LEFT(A14,1)`, `"😀"`, `"�"`},
	{`LEFT(A1)`, `"a"`, ``},
	{`LEFT(A1,0)`, `""`, ``},
	{`LEFT(A1,-1)`, `Err:502`, `#VALUE!`},
	{`LEFT(A5,3)`, `"12."`, ``},
	{`RIGHT(A1,3)`, `"ple"`, ``},
	{`MID(A1,2,3)`, `"ppl"`, ``},
	{`MID(A1,0,3)`, `Err:502`, `#VALUE!`},
	{`MID(A1,9,3)`, `""`, ``},
	{`LEN(A3)`, `12`, ``},
	{`TRIM(A3)`, `"two words"`, ``},
	{`UPPER(A4)`, `"ÜNÏ-CODE X"`, ``},
	{`PROPER(A4)`, `"Ünï-Code X"`, ``},
	{`PROPER("it's 2-way o'NEIL")`, `"It'S 2-Way O'Neil"`, ``},
	{`FIND("p",A1)`, `2`, ``},
	{`FIND("p",A1,3)`, `3`, ``},
	{`FIND("P",A1)`, `#VALUE!`, ``},
	{`FIND("",A1)`, `#VALUE!`, `1`},
	{`SEARCH("P",A1)`, `2`, ``},
	{`SEARCH("a?p",A1)`, `empty`, `1`},
	{`SEARCH("n*a",A2)`, `empty`, `3`},
	{`SUBSTITUTE("aXbXc","X","-")`, `"a-b-c"`, ``},
	{`SUBSTITUTE("aXbXc","X","-",2)`, `"aXb-c"`, ``},
	{`SUBSTITUTE("aaa","aa","b")`, `"ba"`, ``},
	{`REPLACE("abcdef",2,3,"Z")`, `"aZef"`, ``},
	{`REPT("ab",3)`, `"ababab"`, ``},
	{`EXACT("a","A")`, `FALSE`, ``},
	{`CONCATENATE(A1,"-",A5,"-",A9)`, `"apple-12.5-1"`, `"apple-12.5-TRUE"`},
	{`CONCAT(A1:A2,"!",B1:B3)`, `"appleBanana!122"`, ``},
	{`TEXTJOIN(", ",TRUE,A1:A12)`, `"apple, Banana,  two  words , Ünï-code x, 12.5, -7, 0, 1234567.891, 1, 10, cherry"`, `"apple, Banana,  two  words , Ünï-code x, 12.5, -7, 0, 1234567.891, TRUE, 10, cherry"`},
	{`TEXTJOIN("|",FALSE,A9:A12)`, `"1||10|cherry"`, `"TRUE||10|cherry"`},
	{`CHAR(65)`, `"A"`, ``},
	{`CODE("A")`, `65`, ``},
	{`UNICHAR(8364)`, `"€"`, ``},
	{`VALUE("12.5")`, `12.5`, ``},
	{`VALUE("$1,234.50")`, `1234.5`, ``},
	{`VALUE("12%")`, `0.12`, ``},
	{`VALUE("abc")`, `Err:502`, `#VALUE!`},
	{`VALUE("")`, `Err:502`, `#VALUE!`},
	{`T(A1)`, `"apple"`, ``},
	{`T(A5)`, `""`, ``},
	{`N(A1)`, `0`, ``},
	{`N(A9)`, `1`, ``},
	{`N(A5)`, `12.5`, ``},
	{`TEXT(A8,"#,##0.00")`, `"1,234,567.89"`, ``},
	{`TEXT(A8,"0")`, `"1234568"`, ``},
	{`TEXT(0.256,"0.0%")`, `"25.6%"`, ``},
	{`TEXT(45000,"yyyy-mm-dd")`, `"2023-03-15"`, ``},
	{`TEXT(45000.75,"dd/mm/yyyy hh:mm")`, `"15/03/2023 18:00"`, ``},
	{`TEXT(45000,"mmm d, yyyy")`, `"Mar 15, 2023"`, ``},
	{`TEXT("5","0.00")`, `"5.00"`, ``},
	{`TEXT("abc","0.00")`, `"abc"`, ``},
	{`TEXT(TRUE,"0.00")`, `"1.00"`, `"TRUE"`},
	{`TEXT(1234.5,"$#,##0.00")`, `"$1,234.50"`, ``},
	{`TEXT(5,"000")`, `"005"`, ``},
	{`TEXT(-5,"0;(0)")`, `"(5)"`, ``},
	{`TEXT(1.5,"General")`, `"1.5"`, ``},
	{`TEXT(0.5,"h:mm AM/PM")`, `"12:00 PM"`, ``},
	{`TEXT(3,"")`, `""`, ``},
	{`FIXED(1234.567,1)`, `"1,234.6"`, ``},
	{`FIXED(1234.567,1,TRUE)`, `"1234.6"`, ``},
	{`FIXED(1234.567)`, `"1,234.57"`, ``},
	{`DOLLAR(1234.567)`, `"$1,234.57"`, ``},
	{`DOLLAR(-1234.567,1)`, `"-$1,234.6"`, `"($1,234.6)"`},
	{`ISBLANK(A10)`, `TRUE`, ``},
	{`ISBLANK(A1)`, `FALSE`, ``},
	{`ISNUMBER(A5)`, `TRUE`, ``},
	{`ISNUMBER("5")`, `FALSE`, ``},
	{`ISTEXT(A1)`, `TRUE`, ``},
	{`ISNONTEXT(A10)`, `TRUE`, ``},
	{`ISLOGICAL(A9)`, `TRUE`, ``},
	{`ISERROR(1/0)`, `TRUE`, ``},
	{`ISERR(NA())`, `FALSE`, ``},
	{`ISNA(NA())`, `TRUE`, ``},
	{`IFERROR(1/0,"x")`, `"x"`, ``},
	{`IFERROR(A10,"x")`, `0`, ``},
	{`IFNA(NA(),"n")`, `"n"`, ``},
	{`IFNA(1/0,"n")`, `#DIV/0!`, ``},
	{`IFS(A5<0,"neg",A5>10,"big",TRUE,"mid")`, `"big"`, ``},
	{`IFS(FALSE,1)`, `#N/A`, ``},
	{`XOR(TRUE,TRUE,TRUE)`, `TRUE`, ``},
	{`WEEKNUM(44927,150)`, `52`, `#NUM!`},
	{`WEEKNUM(44927,21)`, `52`, ``},
	{`LEN(REPT("█",12000))`, `12000`, ``},
	{`IF(TRUE,,5)`, `0`, ``},
	{`SQRT(16)`, `4`, ``},
	{`SQRT(-1)`, `Err:502`, `#NUM!`},
	{`POWER(2,10)`, `1024`, ``},
	{`POWER(0,0)`, `1`, `#NUM!`},
	{`0^0`, `1`, `#NUM!`},
	{`POWER(0,-1)`, `#NUM!`, `#DIV/0!`},
	{`POWER(-8,1/3)`, `-2`, `#NUM!`},
	{`PI()`, `3.14159265359`, ``},
	{`EXP(1)`, `2.71828182846`, ``},
	{`LN(10)`, `2.30258509299`, ``},
	{`LOG(8,2)`, `3`, ``},
	{`LOG(100)`, `2`, ``},
	{`LOG(5,1)`, `Err:502`, `#DIV/0!`},
	{`LOG10(1000)`, `3`, ``},
	{`SIGN(A6)`, `-1`, ``},
	{`TRUNC(-7.89)`, `-7`, ``},
	{`TRUNC(7.89,1)`, `7.8`, ``},
	{`TRUNC(1234,-2)`, `1200`, ``},
	{`ROUNDUP(3.14159,3)`, `3.142`, ``},
	{`ROUNDUP(-3.2,0)`, `-4`, ``},
	{`ROUNDUP(1.1,1)`, `1.1`, ``},
	{`ROUNDUP(76.9,0)`, `77`, ``},
	{`ROUNDUP(31415.9,-2)`, `31500`, ``},
	{`ROUNDDOWN(3.99,1)`, `3.9`, ``},
	{`ROUNDDOWN(1.15*100,0)`, `115`, ``},
	{`ROUNDDOWN(-3.99,0)`, `-3`, ``},
	{`CEILING(2.5,1)`, `3`, ``},
	{`CEILING(-2.5,-2)`, `-2`, `-4`},
	{`CEILING(-2.5,2)`, `empty`, `-2`},
	{`CEILING(1.5,0.1)`, `1.5`, ``},
	{`CEILING(2.5,-1)`, `empty`, `#NUM!`},
	{`CEILING(4.42,0.05)`, `4.45`, ``},
	{`FLOOR(2.5,1)`, `2`, ``},
	{`FLOOR(-2.5,-2)`, `-4`, `-2`},
	{`FLOOR(-2.5,2)`, `empty`, `-4`},
	{`FLOOR(2.5,-1)`, `empty`, `#NUM!`},
	{`FLOOR(2.5,0)`, `0`, `#DIV/0!`},
	{`CEILING.MATH(-5.5,2)`, `-4`, ``},
	{`CEILING.MATH(-5.5,2,1)`, `-6`, ``},
	{`CEILING.MATH(6.7)`, `7`, ``},
	{`FLOOR.MATH(-5.5,2)`, `-6`, ``},
	{`FLOOR.MATH(-5.5,2,1)`, `-4`, ``},
	{`MROUND(10,3)`, `9`, ``},
	{`MROUND(-10,-3)`, `-9`, ``},
	{`MROUND(5,-2)`, `6`, `#NUM!`},
	{`MROUND(6.05,0.1)`, `6.1`, ``},
	{`EVEN(3)`, `4`, ``},
	{`EVEN(-1)`, `-2`, ``},
	{`ODD(2)`, `3`, ``},
	{`ODD(0)`, `1`, ``},
	{`ODD(-2)`, `-3`, ``},
	{`FACT(5)`, `120`, ``},
	{`FACT(-1)`, `Err:502`, `#NUM!`},
	{`COMBIN(8,2)`, `28`, ``},
	{`QUOTIENT(-10,3)`, `-3`, ``},
	{`GCD(24,36)`, `12`, ``},
	{`LCM(5,2)`, `10`, ``},
	{`RADIANS(180)`, `3.14159265359`, ``},
	{`DEGREES(PI())`, `180`, ``},
	{`SIN(1)`, `0.841470984808`, ``},
	{`COS(1)`, `0.540302305868`, ``},
	{`TAN(1)`, `1.55740772465`, ``},
	{`ASIN(0.5)`, `0.523598775598`, ``},
	{`ACOS(0.5)`, `1.0471975512`, ``},
	{`ACOS(2)`, `#NUM!`, ``},
	{`ATAN(1)`, `0.785398163397`, ``},
	{`ATAN2(1,2)`, `1.10714871779`, ``},
	{`ATAN2(0,0)`, `0`, `#DIV/0!`},
	{`PRODUCT(B1:B4)`, `20`, ``},
	{`PRODUCT(A1:A2)`, `0`, ``},
	{`SUMSQ(3,4)`, `25`, ``},
	{`DATE(2024,2,30)`, `45352`, ``},
	{`DATE(2024,14,1)`, `45689`, ``},
	{`DATE(99,1,1)`, `36161`, ``},
	{`DATE(24,1,1)`, `45292`, `8767`},
	{`DATE(2024,0,1)`, `45261`, ``},
	{`DATE(2024,1,0)`, `45291`, ``},
	{`DATE(-1,1,1)`, `Err:502`, `#NUM!`},
	{`EDATE(DATE(2024,1,31),1)`, `45351`, ``},
	{`EDATE(DATE(2024,3,31),-1)`, `45351`, ``},
	{`EOMONTH(DATE(2024,1,15),1)`, `45351`, ``},
	{`EOMONTH(DATE(2024,1,15),0)`, `45322`, ``},
	{`TIME(12,30,0)`, `0.520833333333`, ``},
	{`TIME(25,0,0)`, `0.0416666666667`, ``},
	{`TIME(0,-1,0)`, `Err:502`, `#NUM!`},
	{`DAYS(DATE(2024,3,1),DATE(2024,2,1))`, `29`, ``},
	{`DAYS360(DATE(2024,1,31),DATE(2024,3,31))`, `60`, ``},
	{`DAYS360(DATE(2024,2,29),DATE(2024,3,31))`, `30`, ``},
	{`DAYS360(DATE(2024,1,31),DATE(2024,3,31),TRUE)`, `60`, ``},
	{`DAYS360(DATE(2024,2,28),DATE(2024,8,31))`, `183`, ``},
	{`YEARFRAC(DATE(2024,1,1),DATE(2024,7,1))`, `0.5`, ``},
	{`YEARFRAC(DATE(2024,1,1),DATE(2024,7,1),2)`, `0.505555555556`, ``},
	{`YEARFRAC(DATE(2024,1,1),DATE(2024,7,1),3)`, `0.498630136986`, ``},
	{`YEARFRAC(DATE(2024,1,31),DATE(2024,8,31),4)`, `0.583333333333`, ``},
	{`YEARFRAC(DATE(2024,2,29),DATE(2025,2,28))`, `1`, ``},
	{`DATEDIF(DATE(2020,5,20),DATE(2024,3,15),"Y")`, `3`, ``},
	{`DATEDIF(DATE(2020,5,20),DATE(2024,3,15),"M")`, `45`, ``},
	{`DATEDIF(DATE(2020,5,20),DATE(2024,3,15),"D")`, `1395`, ``},
	{`DATEDIF(DATE(2020,5,20),DATE(2024,3,15),"MD")`, `24`, ``},
	{`DATEDIF(DATE(2020,5,20),DATE(2024,3,15),"YM")`, `9`, ``},
	{`DATEDIF(DATE(2020,5,20),DATE(2024,3,15),"YD")`, `300`, ``},
	{`WEEKNUM(DATE(2024,12,30))`, `1`, `53`},
	{`WEEKNUM(DATE(2024,12,30),2)`, `1`, `53`},
	{`WEEKNUM(DATE(2024,12,30),21)`, `1`, ``},
	{`WEEKNUM(DATE(2024,1,7),2)`, `1`, ``},
	{`WEEKNUM(DATE(2024,1,7),14)`, `2`, ``},
	{`ISOWEEKNUM(DATE(2024,12,30))`, `1`, ``},
	{`NETWORKDAYS(DATE(2024,1,1),DATE(2024,1,31))`, `23`, ``},
	{`NETWORKDAYS(DATE(2024,1,31),DATE(2024,1,1))`, `-23`, ``},
	{`NETWORKDAYS(DATE(2024,1,6),DATE(2024,1,7))`, `0`, ``},
	{`NETWORKDAYS(DATE(2024,1,1),DATE(2024,1,31),DATE(2024,1,15))`, `22`, ``},
	{`WORKDAY(DATE(2024,1,1),10)`, `45306`, ``},
	{`WORKDAY(DATE(2024,1,6),1)`, `45299`, ``},
	{`WORKDAY(DATE(2024,1,6),-1)`, `45296`, ``},
	{`WORKDAY(DATE(2024,1,1),10,DATE(2024,1,10))`, `45307`, ``},
	{`WORKDAY(DATE(2024,1,31),-10,DATE(2024,1,22))`, `45307`, ``},
	{`WORKDAY(DATE(2024,1,6),0)`, `45297`, ``},
	{`MEDIAN(D1:D7)`, `4.5`, ``},
	{`MEDIAN(1,2,3,4)`, `2.5`, ``},
	{`MODE(1,2,2,3,3)`, `2`, ``},
	{`MODE(1,2,3)`, `#VALUE!`, `#N/A`},
	{`STDEV(D1:D7)`, `2.16024689947`, ``},
	{`STDEVP(D1:D7)`, `2`, ``},
	{`STDEV.S(D1:D7)`, `2.16024689947`, ``},
	{`VAR(D1:D7)`, `4.66666666667`, ``},
	{`VAR.P(D1:D7)`, `4`, ``},
	{`STDEV(1)`, `#DIV/0!`, ``},
	{`LARGE(D1:D7,2)`, `6.5`, ``},
	{`SMALL(D1:D7,2)`, `2.5`, ``},
	{`LARGE(D1:D7,9)`, `#VALUE!`, `#NUM!`},
	{`RANK(3.5,D1:D7)`, `5`, ``},
	{`RANK(3.5,D1:D7,1)`, `3`, ``},
	{`RANK(3,D1:D7)`, `#N/A`, ``},
	{`RANK.EQ(3.5,D1:D7)`, `5`, ``},
	{`PERCENTILE(D1:D7,0.3)`, `3.3`, ``},
	{`PERCENTILE.INC(D1:D7,1)`, `7.5`, ``},
	{`QUARTILE(D1:D7,1)`, `3`, ``},
	{`QUARTILE(D1:D7,5)`, `Err:502`, `#NUM!`},
	{`COUNTBLANK(A1:A14)`, `1`, ``},
	{`COUNTA(A1:A14)`, `13`, ``},
	{`MAXIFS(D1:D7,B1:B7,2)`, `3.5`, ``},
	{`MINIFS(D1:D7,B1:B7,">1")`, `2.5`, ``},
	{`MAXIFS(D1:D7,B1:B7,99)`, `0`, ``},
	{`SUBTOTAL(9,D1:D7)`, `31.5`, ``},
	{`SUBTOTAL(1,D1:D7)`, `4.5`, ``},
	{`SUBTOTAL(103,A1:A14)`, `13`, ``},
	{`SUBTOTAL(12,D1:D7)`, `Err:502`, `#VALUE!`},
	{`VLOOKUP(2,B1:D7,2,FALSE)`, `"two"`, ``},
	{`VLOOKUP(2,B1:D7,2)`, `"deux"`, ``},
	{`VLOOKUP(4,B1:D7,2)`, `"deux"`, ``},
	{`VLOOKUP(4,B1:D7,2,)`, `#N/A`, ``},
	{`VLOOKUP(0,B1:D7,2)`, `#N/A`, ``},
	{`VLOOKUP("K",B1:D7,2,FALSE)`, `"key"`, ``},
	{`VLOOKUP("k*",B1:D7,2,FALSE)`, `empty`, `"key"`},
	{`VLOOKUP("?2",B1:D7,2,FALSE)`, `empty`, `"key2"`},
	{`VLOOKUP(9,B1:D7,2,FALSE)`, `empty`, `0`},
	{`VLOOKUP(9,B1:D7,4,FALSE)`, `Err:502`, `#REF!`},
	{`VLOOKUP(9,B1:D7,0,FALSE)`, `Err:502`, `#VALUE!`},
	{`VLOOKUP("2",B1:D7,2,FALSE)`, `"two"`, `#N/A`},
	{`VLOOKUP(E9,B1:D7,2,FALSE)`, `#N/A`, ``},
	{`HLOOKUP(1,B1:D3,2,FALSE)`, `2`, ``},
	{`HLOOKUP("one",B1:D3,3,FALSE)`, `"deux"`, ``},
	{`LOOKUP(4,B1:B5,C1:C5)`, `"deux"`, ``},
	{`LOOKUP(4,B1:D5)`, `3.5`, ``},
	{`MATCH("cher*",A1:A14,0)`, `empty`, `12`},
	{`MATCH("CHERRY",A1:A14,0)`, `12`, ``},
	{`MATCH(4,B1:B5)`, `3`, ``},
	{`INDEX(C1:C7,MATCH(5,B1:B7,0))`, `"five"`, ``},
	{`XLOOKUP(5,B1:B7,C1:C7)`, `"five"`, ``},
	{`XLOOKUP(6,B1:B7,C1:C7,"none")`, `"none"`, ``},
	{`XLOOKUP(6,B1:B5,D1:D5,"none",-1)`, `4.5`, ``},
	{`XLOOKUP(6,B1:B5,D1:D5,"none",1)`, `5.5`, ``},
	{`XLOOKUP(2,B1:B7,C1:C7,"none",0,-1)`, `"deux"`, ``},
	{`XLOOKUP("k?",B1:B7,C1:C7,"none",2)`, `empty`, `"key2"`},
	{`XMATCH(5,B1:B7)`, `4`, ``},
	{`ADDRESS(3,28)`, `"$AB$3"`, ``},
	{`ADDRESS(3,28,4)`, `"AB3"`, ``},
	{`ADDRESS(3,28,2,TRUE,"My Sheet")`, `"'My Sheet'.AB$3"`, `"'My Sheet'!AB$3"`},
	{`ADDRESS(3,28,1,FALSE)`, `"R3C28"`, ``},
	{`PMT(0.05/12,360,200000)`, `-1073.64324602`, ``},
	{`PMT(0,10,100)`, `-10`, ``},
	{`PMT(0.01,12,1000,100,1)`, `-95.7759084616`, ``},
	{`PV(0.08/12,240,500)`, `-59777.1458512`, ``},
	{`FV(0.06/12,10,-200,-500,1)`, `2581.40337406`, ``},
	{`FV(0.06,5,,-1000)`, `1338.2255776`, ``},
	{`NPER(0.01,-100,1000)`, `10.5886444594`, ``},
	{`RATE(48,-200,8000)`, `0.0077014724882`, ``},
	{`IPMT(0.1/12,1,36,8000)`, `-66.6666666667`, ``},
	{`PPMT(0.1/12,1,36,8000)`, `-191.470830884`, ``},
	{`IPMT(0.1/12,2,36,8000,0,1)`, `-64.5332989183`, ``},
	{`NPV(0.1,-10000,3000,4200,6800)`, `1188.44341234`, ``},
	{`SLN(30000,7500,10)`, `2250`, ``},
	{`SUMPRODUCT(--(LEFT(A1:A2,1)="a"))`, `1`, ``},
	{`SUMPRODUCT(--ISNUMBER(A1:A14))`, `5`, `4`},
	{`SUMPRODUCT(LEN(A1:A3))`, `23`, ``},
	{`CHOOSE(2,"a","b")`, `"b"`, ``},
	{`YEAR(DATE(2024,5,6))`, `2024`, ``},
	{`TYPE(1)&TYPE("a")&TYPE(1/0)`, `"1216"`, ``},
	{`TYPE({1,2})`, `empty`, `64`},
	{`TYPE(TRUE)`, `empty`, `4`},
	{`ERROR.TYPE(1/0)&ERROR.TYPE(#N/A)&ERROR.TYPE(#REF!)`, `"274"`, ``},
	{`ERROR.TYPE(SQRT(-1))`, `empty`, `6`},
	{`ERROR.TYPE(3)`, `#N/A`, ``},
	{`SINH(1.5)`, `2.12927945509`, ``},
	{`SINH(-0.01)`, `-0.0100001666675`, ``},
	{`COSH(-2)`, `3.76219569108`, ``},
	{`TANH(0.3)`, `0.291312612452`, ``},
	{`TANH(-2)`, `-0.964027580076`, ``},
	{`TANH(1000)`, `1`, ``},
	{`ASINH(0.05)`, `0.0499791900693`, ``},
	{`ASINH(-3)`, `-1.81844645923`, ``},
	{`ASINH(1E300)`, `691.468675079`, ``},
	{`ACOSH(5)`, `2.29243166956`, ``},
	{`ACOSH(0.5)`, `Err:502`, `#NUM!`},
	{`ATANH(0.3)`, `0.309519604203`, ``},
	{`ATANH(1)`, `Err:502`, `#NUM!`},
	{`SQRTPI(2)`, `2.50662827463`, ``},
	{`PERMUT(5,2)`, `20`, ``},
	{`PERMUT(3,5)`, `Err:502`, `#NUM!`},
	{`CEILING.PRECISE(-4.3,-2)`, `-4`, ``},
	{`FLOOR.PRECISE(-4.3,2)`, `-6`, ``},
	{`ISO.CEILING(4.3)`, `5`, ``},
	{`HEX2DEC("ff")`, `255`, ``},
	{`HEX2DEC("FFFFFFFFFE")`, `-2`, ``},
	{`HEX2DEC("")`, `0`, ``},
	{`HEX2DEC("XY")`, `Err:502`, `#NUM!`},
	{`HEX2DEC("10000000000")`, `Err:502`, `#NUM!`},
	{`HEX2BIN("F",8)`, `"00001111"`, ``},
	{`DEC2HEX(255.9)`, `"FF"`, ``},
	{`DEC2HEX(-1,2)`, `"FFFFFFFFFF"`, ``},
	{`DEC2HEX(255,1)`, `Err:502`, `#NUM!`},
	{`DEC2BIN(-3)`, `"1111111101"`, ``},
	{`DEC2BIN(512)`, `Err:502`, `#NUM!`},
	{`DEC2OCT(64)`, `"100"`, ``},
	{`BIN2DEC(101)`, `5`, ``},
	{`OCT2HEX("17",4)`, `"000F"`, ``},
	{`OCT2DEC("7777777777")`, `-1`, ``},
	{`SUBTOTAL(9,B1:B5)`, `19`, ``},
	{`SUBTOTAL(103,A1:A15)`, `13`, ``},
	{`SUBTOTAL(102,A1:A15)`, `5`, `4`},
	{`SUBTOTAL(107,D1:D7)`, `2.16024689947`, ``},
	{`MINIFS(D1:D7,B1:B7,">1",C1:C7,"t*")`, `empty`, `2.5`},
	{`MAXIFS(D1:D7,B1:B7,77)`, `0`, ``},
	{`TEXTJOIN(",",TRUE,A1:A15)`, `"apple,Banana, two  words ,Ünï-code x,12.5,-7,0,1234567.891,1,10,cherry,b*d,😀z"`, `"apple,Banana, two  words ,Ünï-code x,12.5,-7,0,1234567.891,TRUE,10,cherry,b*d,😀z"`},
	{`TEXTJOIN(",",FALSE,A8:A12)`, `"1234567.891,1,,10,cherry"`, `"1234567.891,TRUE,,10,cherry"`},
	{`TEXTJOIN("-",TRUE,B1:C2,"z",3)`, `"1-one-2-two-z-3"`, ``},
	{`CONCAT(A1:A3)`, `"appleBanana two  words "`, ``},
	{`CONCAT(B1:C2,"x",1.5)`, `"1one2twox1.5"`, ``},
	{`XLOOKUP(6,B1:B7,C1:C7,"none",-1)`, `"five"`, ``},
	{`XLOOKUP(6,B1:B7,C1:C7,"none",1)`, `empty`, `0`},
	{`XLOOKUP("K",B1:B7,C1:C7)`, `"key"`, ``},
	{`XLOOKUP("?2",B1:B7,C1:C7,"none",2)`, `empty`, `"key2"`},
	{`XMATCH(2,B1:B7)`, `2`, ``},
	{`XMATCH(3,B1:B7,1)`, `4`, ``},
	{`XMATCH(3,B1:B7,-1)`, `2`, ``},
	{`XMATCH(2,B1:B7,0,-1)`, `3`, ``},
	{`STDEV.P(D1:D7)`, `2`, ``},
	{`VAR.S(D1:D7)`, `4.66666666667`, ``},
	{`MODE.SNGL(1,2,2,3)`, `2`, ``},
	{`RANK.EQ(2.5,D1:D7)`, `6`, ``},
	{`RANK.EQ(2.5,D1:D7,1)`, `2`, ``},
	{`PERCENTILE.INC(D1:D7,0.9)`, `6.9`, ``},
	{`QUARTILE.INC(D1:D7,3)`, `6`, ``},
	{`IFS(FALSE,1,TRUE,2)`, `2`, ``},
	{`IFNA(NA(),"x")`, `"x"`, ``},
	{`UNICODE("€")`, `8364`, ``},
	{`CEILING.MATH(-4.3,2)`, `-4`, ``},
	{`FLOOR.MATH(-4.3,2)`, `-6`, ``},
	{`CEILING.MATH(4.3)`, `5`, ``},
	{`MATCH(5,B1:B5)`, `4`, ``},
	{`MATCH(2,B1:B5)`, `3`, ``},
	{`MATCH("key*",C1:C7,0)`, `empty`, `6`},
	{`MATCH(0.5,B1:B5)`, `#N/A`, ``},
	{`VLOOKUP(5,B1:D7,3,0)`, `4.5`, ``},
	{`VLOOKUP(5,B1:D7,3,)`, `4.5`, ``},
	{`LOOKUP(4,B1:B5,D1:D5)`, `3.5`, ``},
	{`HLOOKUP("one",B1:D3,3,0)`, `"deux"`, ``},
	{`INDEX(B1:D7,3,2)`, `"deux"`, ``},
	{`COUNTBLANK(A1:A20)`, `7`, ``},
	{`SQRT(4)&"x"`, `"2x"`, ``},
	{`IFERROR(1/0,"bad")`, `"bad"`, ``},
	{`IFERROR(VLOOKUP(99,B1:D7,2,0),"none")`, `"none"`, ``},
	{`VLOOKUP(99,B1:D7,2,0)`, `#N/A`, ``},
	{`VLOOKUP("x",B1:D7,4,0)`, `Err:502`, `#REF!`},
	{`VLOOKUP(1,B1:D7,0,0)`, `Err:502`, `#VALUE!`},
	{`TEXT(DATE(2024,2,29),"dddd d mmmm yyyy")`, `"Thursday 29 February 2024"`, ``},
	{`TEXT(12,"[<10]0;[>=10]#\ "&CHAR(34)&"big"&CHAR(34))`, `"12 big"`, ``},
	{`TEXT(1.5,"# ?/?")`, `"1 1/2"`, ``},
	{`TEXT(45000.75,"yyyy-mm-dd hh:mm")`, `"2023-03-15 18:00"`, ``},
	{`TEXT(1234567.891,"General")`, `"1234567.891"`, ``},
	{`MEDIAN(D1:D6)`, `4`, ``},
	{`LARGE(D1:D7,8)`, `#VALUE!`, `#NUM!`},
	{`COUNTBLANK(C1:C7)`, `1`, ``},
	{`PRODUCT(B1:B3)`, `4`, ``},
	{`PRODUCT(E1:E3)`, `0`, ``},
	{`SUMSQ(1,2,3)`, `14`, ``},
	{`ROUNDUP(-2.341,2)`, `-2.35`, ``},
	{`ROUNDDOWN(-2.349,2)`, `-2.34`, ``},
	{`ROUNDUP(1234,-2)`, `1300`, ``},
	{`0^-1`, `#NUM!`, `#DIV/0!`},
	{`"5"+1`, `6`, ``},
	{`"a"&1.10`, `"a1.1"`, ``},
	{`"a"&1/3`, `"a0.333333333333333"`, ``},
	{`"a"&1E-7`, `"a0.0000001"`, ``},
}

// TestFunctions_Names reads the names of the later functions with the prefix
// each format gives them.
func TestFunctions_Names(t *testing.T) {
	doc := functionsDoc("_xlfn.XLOOKUP(5,B1:B7,C1:C7)", "_xlfn._xlws.XMATCH(5,B1:B7)", "COM.MICROSOFT.IFS(TRUE,3)", "_xlfn.STDEV.P(D1:D7)", "_xlfn.NOSUCH(1)")
	doc.ExcelRules = true
	if got, want := computedFunctions(t, doc), []string{`"five"`, "4", "3", "2", "empty"}; !slices.Equal(got, want) {
		t.Errorf("results %v, want %v", got, want)
	}
}

// TestFunctions_UnsortedLookup finds in cells that do not rise what Excel does.
//
// # Corpus evidence
//
//   - poi/xlsx: spreadsheet/FormulaEvalTestData_Copy.xlsx, saved by Excel, holds
//     "endsWithSpace ", beside 534, for LOOKUP(534,B6:B15,E6:E15).
func TestFunctions_UnsortedLookup(t *testing.T) {
	s := &Sheet{Name: "S", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "INTEGRAL", nil)}}}}
	for i, n := range []float64{0, 1, 2, 534, 9999999999, -9999999999, -534, -2, -1} {
		s.Rows = append(s.Rows, Row{Index: i + 1, Cells: []Cell{numCell(0, n, nil)}})
	}
	s.Rows = append(s.Rows, Row{Index: 20, Cells: []Cell{{Column: 7, Formula: "MATCH(534,A1:A10)", NoResult: true}}})
	doc := newDoc(s)
	doc.ExcelRules = true
	if got := computedFunctions(t, doc); !slices.Equal(got, []string{"5"}) {
		t.Errorf("MATCH(534,A1:A10) = %v, want 5", got)
	}
}

func TestFunctions(t *testing.T) {
	formulas := make([]string, len(functionCases))
	for i, tc := range functionCases {
		formulas[i] = tc.formula
	}
	for _, excel := range []bool{false, true} {
		doc := functionsDoc(formulas...)
		doc.ExcelRules = excel
		for i, got := range computedFunctions(t, doc) {
			tc := functionCases[i]
			want := tc.calc
			if excel && tc.excel != "" {
				want = tc.excel
			}
			if got != want {
				t.Errorf("excel %v: %s = %s, want %s", excel, tc.formula, got, want)
			}
		}
	}
}

// TestFunctions_OneCellOfARange reads a range where one value goes as its cell
// on the formula's row or column, but in an array formula and in the arguments
// that take arrays.
func TestFunctions_OneCellOfARange(t *testing.T) {
	for _, tc := range []struct {
		row, col int
		formula  string
		array    bool
		want     string
	}{
		{1, 7, "D1:D7*2", false, "5"},
		{2, 7, "D1:D7*2", false, "7"},
		{1, 7, "-D1:D7", false, "-2.5"},
		{1, 7, `C1:C7&"!"`, false, `"two!"`},
		{1, 7, `IF(D1:D7>2,"up","down")`, false, `"up"`},
		{0, 7, `IF(D1:D7>2,"up","down")`, false, `"down"`},
		{1, 7, "ABS(D1:D7)", false, "2.5"},
		{2, 7, "ABS(D1:D7)", false, "3.5"},
		{1, 7, "LEFT(C1:C7,2)", false, `"tw"`},
		{1, 7, "VLOOKUP(B1:B7,B1:C7,2,FALSE)", false, `"two"`},
		{1, 7, "SUM(D1:D7*2)", false, "5"},
		{1, 7, "D1:D7", false, "2.5"},
		{20, 1, "B1:D1", false, "1"},
		{20, 3, "A1:D1+1", false, "2.5"},
		{20, 7, "D1:D7*2", false, "#VALUE!"},
		{1, 7, "A1:D3*2", false, "#VALUE!"},
		{1, 7, "D1:D7*2", true, "3"},
		{1, 7, "SUMPRODUCT(SUM(D1:D7*2))", false, "63"},
		{1, 7, "LOOKUP(2,1/(D1:D7>2),D1:D7)", false, "7.5"},
		{1, 7, "LOOKUP(2.6,IF(D1:D7>2,D1:D7))", false, "empty"},
	} {
		doc := functionsDoc()
		doc.ExcelRules = true
		s := doc.Sheets[0]
		cell := Cell{Column: tc.col, Formula: tc.formula, NoResult: true, Array: tc.array}
		if tc.row < len(s.Rows) {
			s.Rows[tc.row].Cells = append(s.Rows[tc.row].Cells, cell)
		} else {
			s.Rows = append(s.Rows, Row{Index: tc.row, Cells: []Cell{cell}})
		}
		out := newBuilder(context.Background(), doc, nil, office.Options{}).formulasOf(t, doc)
		cells := out.Sheets[0].Rows[min(tc.row, len(s.Rows)-1)].Cells
		if got := shownValue(cells[len(cells)-1].Value); got != tc.want {
			t.Errorf("row %d column %d, array %v: %s = %s, want %s", tc.row, tc.col, tc.array, tc.formula, got, tc.want)
		}
	}
}

// TestFunctions_OneFormulaInManyRows fills a column with one formula over the
// same range, whose result is not kept from one row to the next.
func TestFunctions_OneFormulaInManyRows(t *testing.T) {
	doc := functionsDoc()
	doc.ExcelRules = true
	s := doc.Sheets[0]
	for i := range 7 {
		s.Rows[i].Cells = append(s.Rows[i].Cells, Cell{Column: 7, Formula: "ABS(D1:D7)", NoResult: true})
	}
	got := computedFunctions(t, doc)
	if want := []string{"1.5", "2.5", "3.5", "4.5", "5.5", "6.5", "7.5"}; !slices.Equal(got, want) {
		t.Errorf("ABS(D1:D7) down a column = %v, want %v", got, want)
	}
}

// TestFunctions_Subtotal leaves out the rows a filter hides and the cells that
// hold a subtotal, and past 100 the rows hidden by hand.
func TestFunctions_Subtotal(t *testing.T) {
	doc := functionsDoc("SUBTOTAL(9,D1:D8)", "SUBTOTAL(109,D1:D8)", "SUBTOTAL(3,D1:D8)", "SUBTOTAL(103,D1:D8)", "SUBTOTAL(5,D1:D8)", "SUM(D1:D8)")
	doc.ExcelRules = true
	rows := doc.Sheets[0].Rows
	rows[0].Hidden = true
	rows[1].Hidden, rows[1].Filtered = true, true
	total := numCell(3, 1000, nil)
	total.Subtotal = true
	rows[7].Cells = append(rows[7].Cells, total)
	got := computedFunctions(t, doc)
	if want := []string{"29", "27.5", "6", "5", "1.5", "1031.5"}; !slices.Equal(got, want) {
		t.Errorf("subtotals = %v, want %v", got, want)
	}
}

// TestCallsSubtotal finds a call of SUBTOTAL or AGGREGATE in any case and at
// any depth, and takes no memory to look for it.
func TestCallsSubtotal(t *testing.T) {
	for f, want := range map[string]bool{
		"SUBTOTAL(9,A1)": true, "1+subtotal(9,A1)": true, "IF(A1,Aggregate(9,5,B1),0)": true,
		"SUM(A1)": false, "SUBTOTAL": false, "SUBTOTALS(1)": false, "\"é\"&LEN(A1)": false, "(": false, "": false,
	} {
		if CallsSubtotal(f) != want {
			t.Errorf("CallsSubtotal(%q) = %v", f, !want)
		}
	}
	if n := testing.AllocsPerRun(10, func() { CallsSubtotal("round(sum(a1:a200)*if(b7>0,b7,1),2)") }); n != 0 {
		t.Errorf("%v allocations, want none", n)
	}
}

// TestFunctions_Noncharacter keeps the stored result of UNICHAR of a
// noncharacter, and computes that of the characters beside it.
func TestFunctions_Noncharacter(t *testing.T) {
	for code, want := range map[string]string{"65533": "\ufffd", "65534": "kept", "65535": "kept", "131071": "kept", "64975": "\ufdcf", "64976": "kept", "65007": "kept", "65008": "\ufdf0"} {
		doc := functionsDoc("UNICHAR(" + code + ")")
		cell := &doc.Sheets[0].Rows[len(doc.Sheets[0].Rows)-1].Cells[0]
		cell.NoResult, cell.Value = false, Value{Kind: Text, Text: "kept"}
		if got := computedFunctions(t, doc); !slices.Equal(got, []string{`"` + want + `"`}) {
			t.Errorf("UNICHAR(%s) = %q, want %q", code, got, want)
		}
	}
}

// TestFunctions_Moment shows the moment of the print in the cells of a
// workbook that holds none, and the one it was saved at in the others.
func TestFunctions_Moment(t *testing.T) {
	doc := functionsDoc("TODAY()", "TODAY()")
	doc.ExcelRules = true
	kept := &doc.Sheets[0].Rows[len(doc.Sheets[0].Rows)-1].Cells[0]
	kept.NoResult, kept.Value = false, Value{Kind: Number, Number: 40000}
	if got := computedFunctions(t, doc); !slices.Equal(got, []string{"46370", "40000"}) {
		t.Errorf("TODAY() = %v, want 46370 and the stored 40000", got)
	}
}

// TestFunctions_EmptyStrings counts the cells that hold an empty string with
// those that hold something, and with the blank ones.
func TestFunctions_EmptyStrings(t *testing.T) {
	for _, whole := range []bool{false, true} {
		doc := functionsDoc("COUNTA(A1:A14)", "COUNTBLANK(A1:A14)", "SUBTOTAL(3,A1:A14)", "ISBLANK(A10)", "ISBLANK(A40)")
		doc.ExcelRules, doc.Recalculated = true, whole
		doc.Sheets[0].Rows[9].Cells = append([]Cell{{Column: 0, EmptyText: true}}, doc.Sheets[0].Rows[9].Cells...)
		if got, want := computedFunctions(t, doc), []string{"14", "1", "14", "FALSE", "TRUE"}; !slices.Equal(got, want) {
			t.Errorf("recalculated %v: %v, want %v", whole, got, want)
		}
	}
}

// TestFunctions_SortedLookup halves a column that has gaps, texts among its
// numbers and equal ones, and finds what a walk of it does.
func TestFunctions_SortedLookup(t *testing.T) {
	s := &Sheet{Name: "S"}
	place := map[float64]int{}
	last := 0.0
	for i := range 200 {
		row := Row{Index: i * 3}
		switch {
		case i%7 == 3:
			row.Cells = append(row.Cells, textCell(0, "note", nil))
		default:
			last += float64(i % 3)
			row.Cells = append(row.Cells, numCell(0, last, nil))
			place[last] = i*3 + 1
		}
		s.Rows = append(s.Rows, row)
	}
	var want []string
	for x := range int(last) + 3 {
		f := fmt.Sprintf("MATCH(%d,A1:A600)", x)
		at := 0
		for v, p := range place {
			if v <= float64(x) {
				at = max(at, p)
			}
		}
		want = append(want, map[bool]string{true: strconv.Itoa(at), false: errNA}[at > 0])
		s.Rows = append(s.Rows, Row{Index: 700 + x, Cells: []Cell{{Column: 7, Formula: f, NoResult: true}}})
	}
	for _, excel := range []bool{false, true} {
		doc := newDoc(s)
		doc.ExcelRules = excel
		if got := computedFunctions(t, doc); !slices.Equal(got, want) {
			t.Errorf("excel %v: places %v, want %v", excel, got, want)
		}
	}
}

// TestFunctions_LongTexts refuses the texts past what a cell holds before it
// makes them.
func TestFunctions_LongTexts(t *testing.T) {
	doc := functionsDoc(`REPT("ab",16383)`, `REPT("ab",16384)`, `SUBSTITUTE(H101,"a",H101)`, `CONCATENATE(H101,H101)`, `TEXTJOIN(H101,TRUE,A1:A14)`, `TEXTJOIN(",",FALSE,A1:XFD1048576)`, `LEN(H101)`)
	doc.ExcelRules = true
	got := computedFunctions(t, doc)
	want := []string{strconv.Quote(strings.Repeat("ab", 16383)), errValue, errValue, errValue, errValue, errValue, "32766"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("formula %d = %.40s, want %.40s", i, got[i], want[i])
		}
	}
}

// TestFunctions_WithinTheirBounds computes what no bound of the application
// stands against: a text of few characters joined from many empty cells, a
// criterion of 255 characters that take more bytes, and a number rounded past
// its digits.
func TestFunctions_WithinTheirBounds(t *testing.T) {
	doc := functionsDoc(`TEXTJOIN("",FALSE,C1:C1048576)`, `COUNTIF(A1:A14,REPT("é",255))`, `COUNTIF(A1:A14,REPT("é",256))`, "ROUND(1234,-400)", "FIXED(1234,-400)")
	doc.ExcelRules = true
	if got, want := computedFunctions(t, doc), []string{`"onetwodeuxfivekeykey2"`, "0", "empty", "0", `"0"`}; !slices.Equal(got, want) {
		t.Errorf("results %v, want %v", got, want)
	}
}

// TestFunctions_DeepAndLong computes a formula that nests more parentheses than
// the formulas its cells reach from one another may, directly and from another
// cell, and one of 8,192 characters that take more bytes.
func TestFunctions_DeepAndLong(t *testing.T) {
	nested := strings.Repeat("(1+", 200) + "1" + strings.Repeat(")", 200)
	doc := functionsDoc(nested, "H101+1", `LEN("`+strings.Repeat("é", 8000)+`")`, strings.Repeat("(1+", 300)+"1"+strings.Repeat(")", 300))
	doc.ExcelRules = true
	if got, want := computedFunctions(t, doc), []string{"201", "202", "8000", "empty"}; !slices.Equal(got, want) {
		t.Errorf("results %v, want %v", got, want)
	}
}

// TestFunctions_SpaceAfterAReference reads a reference and a name that a space
// follows whole.
func TestFunctions_SpaceAfterAReference(t *testing.T) {
	doc := functionsDoc("B5 +1", "B5  *2 - D1", "$B$5 >8", "SUM(B4:B5 )", "SUM (B1:B5) +1", "Rate +1", "S!B5 +1")
	doc.Names = []DefinedName{{Name: "Rate", Sheet: -1, Formula: "S!$B$4"}}
	if got, want := computedFunctions(t, doc), []string{"10", "16.5", "TRUE", "14", "20", "6", "10"}; !slices.Equal(got, want) {
		t.Errorf("results %v, want %v", got, want)
	}
}

// TestFunctions_Signs reads any run of signs, and of names that each hold one,
// on a stack that does not grow with them.
func TestFunctions_Signs(t *testing.T) {
	const names = 100
	run := strings.Repeat("-", 8000)
	doc := functionsDoc("-B5", "--B5", "-+-+-B5", "--A11", "+A1", "--A1", "2^--2", "--5%", run+"B5", "N0")
	for i := range names {
		next := "S!$B$5"
		if i < names-1 {
			next = fmt.Sprintf("N%d", i+1)
		}
		doc.Names = append(doc.Names, DefinedName{Name: fmt.Sprintf("N%d", i), Sheet: -1, Formula: run + next})
	}
	if got, want := computedFunctions(t, doc), []string{"-9", "9", "-9", "10", `"apple"`, "#VALUE!", "4", "0.05", "9", "9"}; !slices.Equal(got, want) {
		t.Errorf("results %v, want %v", got, want)
	}
}

// TestFunctions_TextsThatAreNoNumbers keeps from arithmetic the texts Go alone
// reads as numbers.
func TestFunctions_TextsThatAreNoNumbers(t *testing.T) {
	doc := functionsDoc(`"nan"+1`, `"inf"+1`, `"-Infinity"+1`, `"0x1p4"+1`, `" 1.5e1 "+1`)
	if got, want := computedFunctions(t, doc), []string{"#VALUE!", "#VALUE!", "#VALUE!", "#VALUE!", "16"}; !slices.Equal(got, want) {
		t.Errorf("results %v, want %v", got, want)
	}
}

// TestFunctions_AfterUnknownNames computes a function first called after more
// unknown ones than the evaluator keeps.
func TestFunctions_AfterUnknownNames(t *testing.T) {
	formulas := make([]string, 0, maxKeptFunctions+2)
	for i := range maxKeptFunctions + 1 {
		formulas = append(formulas, fmt.Sprintf("MADE.UP%d(1)", i))
	}
	got := computedFunctions(t, functionsDoc(append(formulas, `LEN("four")`)...))
	if last := got[len(got)-1]; last != "4" {
		t.Errorf("LEN after %d unknown functions gives %s, want 4", len(formulas), last)
	}
}

// TestFunctions_TextRepeated refuses a text that a format would repeat past what
// a cell holds, without making it.
func TestFunctions_TextRepeated(t *testing.T) {
	doc := functionsDoc(`TEXT(REPT("ab",10000),"`+strings.Repeat("@", 1000)+`")`, `LEN(TEXT(REPT("ab",10000),"@"))`, `TEXT("ab","@@@")`)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := computedFunctions(t, doc)
	runtime.ReadMemStats(&after)
	if want := []string{"#VALUE!", "20000", `"ababab"`}; !slices.Equal(got, want) {
		t.Errorf("results %v, want %v", got, want)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 4<<20 {
		t.Errorf("%d bytes allocated, want 4 MB at most: the text takes 20 MB", n)
	}
}

// TestDisplay_RepeatedText fails a conversion whose budget does not hold the
// text a format makes of a cell's.
func TestDisplay_RepeatedText(t *testing.T) {
	st := &Style{Format: strings.Repeat("@", 200), Align: Alignment{Wrap: true}}
	doc := newDoc(&Sheet{Name: "S", Rows: []Row{{Cells: []Cell{textCell(0, strings.Repeat("ab ", 30000), st)}}}})
	ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 8 << 20})
	defer done()
	b := newBuilder(ctx, doc, nil, office.Options{})
	g := newGrid(ctx, doc, doc.Sheets[0])
	pb := &pageBuilder{builder: b, g: g}
	cell := &doc.Sheets[0].Rows[0].Cells[0]
	if _, ok := pb.display(&unit{cell: cell, st: st, w: 100, h: 12}, false); ok {
		t.Error("the text is made, want the budget to refuse it")
	}
	if ctx.Err() == nil {
		t.Error("the conversion goes on, want the refusal to stop it")
	}
}

// TestFunctions_NoFiniteCell reads a cell whose number is not one as an error,
// which the functions that sort, count and convert numbers pass on.
func TestFunctions_NoFiniteCell(t *testing.T) {
	formulas := []string{
		"LARGE(I201:I203,1)", "MODE(I201:I203)", "AGGREGATE(14,4,I201:I203,1)", "DEC2BIN(I201)", "PERCENTRANK(I201:I203,1)", `FIND("a","aa",I201)`,
		"IRR()", "NPV()",
	}
	doc := functionsDoc(formulas...)
	doc.ExcelRules = true
	for i, n := range []float64{math.NaN(), 1, 1} {
		doc.Sheets[0].Rows = append(doc.Sheets[0].Rows, Row{Index: 200 + i, Cells: []Cell{numCell(8, n, nil)}})
	}
	e := newFormulaEval(t.Context(), doc)
	for i, f := range formulas {
		v, _ := e.compute([3]int{0, 100 + i, 7})
		want := errNum
		if i > 5 {
			want = "empty"
		}
		if got := shownValue(v.v); got != want {
			t.Errorf("%s = %s, want %s", f, got, want)
		}
	}
}

// TestFunctions_CountsWhatTheyRead counts the empty cells a join walks and the
// ranges a conditional function reads for each cell.
func TestFunctions_CountsWhatTheyRead(t *testing.T) {
	doc := functionsDoc(`TEXTJOIN(",",FALSE,Z1:Z100000)`, "COUNTIFS("+strings.Repeat("D1:D7,\">0\",", 99)+"D1:D7,\">0\")")
	for i, least := range []int{100_000, 700} {
		e := newFormulaEval(t.Context(), doc)
		if e.compute([3]int{0, 100 + i, 7}); e.steps < least {
			t.Errorf("formula %d counted %d steps, want %d", i, e.steps, least)
		}
	}
}

// TestFunctions_LargeDivisors ends the least common multiple of numbers whose
// multiple no number holds.
func TestFunctions_LargeDivisors(t *testing.T) {
	var primes []string
	for n := int64(9007199254740881); len(primes) < 40; n -= 2 {
		primes = append(primes, strconv.FormatInt(n, 10))
	}
	doc := functionsDoc("LCM("+strings.Join(primes, ",")+")", "GCD("+strings.Join(primes, ",")+")", "LCM(94906265,94906267)", "LCM(4,6,10)")
	doc.ExcelRules = true
	if got, want := computedFunctions(t, doc), []string{errNum, "1", errNum, "60"}; !slices.Equal(got, want) {
		t.Errorf("results %v, want %v", got, want)
	}
}

// TestFunctions_PatternStops ends a search by a long pattern in a long text once the context does.
func TestFunctions_PatternStops(t *testing.T) {
	doc := functionsDoc(`SEARCH("*"&REPT("a",16000)&"b",REPT("a",32000))`)
	doc.ExcelRules = true
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := newBuilder(ctx, doc, nil, office.Options{}).applyFormulas(doc); err == nil {
		t.Error("the search went to its end")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the search stopped after %v", d)
	}
}

// TestFunctions_PatternOnce looks for what follows a star once: a place after
// the first one the start of the pattern matches cannot do better.
func TestFunctions_PatternOnce(t *testing.T) {
	doc := functionsDoc(`SEARCH("*"&REPT("a",200)&"b",REPT("a",20000))`, `SEARCH("?~*c*b","ab*cacb")`, `SEARCH("~**b","aa*ab")`, `SEARCH("a*c","abab")`)
	doc.ExcelRules = true
	b := newBuilder(t.Context(), doc, nil, office.Options{})
	e := newFormulaEval(b.ctx, doc)
	for i, want := range []string{errValue, "2", "3", errValue} {
		v, ok := e.compute([3]int{0, 100 + i, 7})
		if got := shownValue(v.v); !ok || got != want {
			t.Errorf("formula %d = %s, want %s", i, got, want)
		}
	}
	if e.matched > 10_000_000 {
		t.Errorf("the searches compared %d characters", e.matched)
	}
}

// TestFunctions_NoNumber gives an error for a text that spells a number no
// cell holds.
func TestFunctions_NoNumber(t *testing.T) {
	doc := functionsDoc(`GCD("nan",4)`, `LCM("nan",4)`, `GCD(H201,4)`, `SUM("inf",1)`)
	doc.Sheets[0].Rows = append(doc.Sheets[0].Rows, Row{Index: 200, Cells: []Cell{textCell(7, "NaN", nil)}})
	if got, want := computedFunctions(t, doc), []string{errValue, errValue, errValue, errValue, `"NaN"`}; !slices.Equal(got, want) {
		t.Errorf("results %v, want %v", got, want)
	}
}

// TestFunctions_Arrays gives a function of one value over a range, inside
// SUMPRODUCT, one result for each cell, or keeps the stored result.
func TestFunctions_Arrays(t *testing.T) {
	for _, tc := range []struct{ formula, want string }{
		{"SUMPRODUCT(ROW(D1:D4))", "10"},
		{"SUMPRODUCT(ROW(D1:D2000))", "2001000"},
		{"SUMPRODUCT(COLUMN(A1:D1)*1)", "10"},
		{"SUMPRODUCT((MOD(ROW(D1:D4),2)=1)*D1:D4)", "5"},
		{"SUMPRODUCT(ROW(A1:D4))", "10"},
		{"SUMPRODUCT(XOR(D1:D3)*1)", "1"},
		{"SUMPRODUCT(LARGE(D1:D4,ROW(A1:A3)))", "10.5"},
		{"SUMPRODUCT(SUBTOTAL(9,OFFSET(D1,ROW(D1:D4)-ROW(D1),0))*1)", "kept"},
		{"SUMPRODUCT(CHOOSE(B1:B3,10,20,30))", "kept"},
		{"SUM(ROW(D1:D4))", "kept"},
		{"ROW(D2:D4)", "2"},
		{"CHOOSE(B101,10,20,30)", "20"},
	} {
		doc := functionsDoc(tc.formula)
		rows := doc.Sheets[0].Rows
		cell := &rows[len(rows)-1].Cells[0]
		cell.NoResult, cell.Value = false, Value{Kind: Text, Text: "kept"}
		rows[len(rows)-1].Cells = append([]Cell{numCell(1, 2, nil)}, rows[len(rows)-1].Cells...)
		if tc.want == "kept" {
			tc.want = `"kept"`
		}
		if got := computedFunctions(t, doc); got[0] != tc.want {
			t.Errorf("%s = %s, want %s", tc.formula, got[0], tc.want)
		}
	}
}

// TestFunctions_Language keeps the stored result of a function that reads or
// writes by the language of the user, and computes it where there is none.
func TestFunctions_Language(t *testing.T) {
	for _, tc := range []struct{ formula, computed, stored string }{
		{`TEXT(45296,"yyyy")`, `"2024"`, `"kept"`},
		{`TEXT(45296,"TT.MM.JJJJ")`, `"TT.01.JJJJ"`, `"kept"`},
		{`TEXT(1234.5,"#.##0,00")`, `"1234.500,00"`, `"kept"`},
		{`TEXT(7,"000")`, `"007"`, `"007"`},
		{`TEXT("2024-01-05","0")`, "empty", `"kept"`},
		{`TEXT("words","0")`, `"words"`, `"words"`},
		{`VALUE("1.5")`, "1.5", `"kept"`},
		{`VALUE("15")`, "15", "15"},
		{"DOLLAR(1.5)", `"$1.50"`, `"kept"`},
		{"FIXED(1.5)", `"1.50"`, `"kept"`},
	} {
		for _, stored := range []bool{false, true} {
			doc := functionsDoc(tc.formula)
			rows := doc.Sheets[0].Rows
			want := tc.computed
			if stored {
				rows[len(rows)-1].Cells[0].NoResult, rows[len(rows)-1].Cells[0].Value = false, Value{Kind: Text, Text: "kept"}
				want = tc.stored
			}
			if got := computedFunctions(t, doc); got[0] != want {
				t.Errorf("stored %v: %s = %s, want %s", stored, tc.formula, got[0], want)
			}
		}
	}
}

// TestFunctions_References passes over the text of a reference to one cell and
// counts the cell of a formula that reads an empty one as 0.
func TestFunctions_References(t *testing.T) {
	doc := functionsDoc("PRODUCT(A1,B2)", "MEDIAN(A1,B2)", "STDEV(A1,1,3)", "SUM(A1,B2)", "COUNT(A1,4)", "Z50", "COUNT(H106:H106)", "PRODUCT(H106,4)", "ISBLANK(H106)", "COUNTA(H106:H106)", "COUNTBLANK(H106:H106)", "AVERAGE(H106:H106,4)", "AVERAGE(H105:H106,4)")
	got := computedFunctions(t, doc)
	got = slices.Delete(got, 5, 6)
	if want := []string{"2", "2", "1.41421356237", "2", "1", "1", "0", "FALSE", "1", "0", "2", "1.66666666667"}; !slices.Equal(got, want) {
		t.Errorf("results %v, want %v", got, want)
	}
}

// TestFunctions_MomentByName reads the moment through a name in a cell that
// holds a result and in one that holds none, whichever comes first.
func TestFunctions_MomentByName(t *testing.T) {
	doc := functionsDoc("Stamp", "Stamp")
	doc.ExcelRules = true
	doc.Names = append(doc.Names, DefinedName{Name: "Stamp", Sheet: -1, Formula: "INT(NOW())"})
	kept := &doc.Sheets[0].Rows[len(doc.Sheets[0].Rows)-1].Cells[0]
	kept.NoResult, kept.Value = false, Value{Kind: Number, Number: 1}
	if got := computedFunctions(t, doc); !slices.Equal(got, []string{"46370", "1"}) {
		t.Errorf("Stamp = %v, want 46370 and the stored 1", got)
	}
}

// TestFunctions_RankColumn sorts the range of a column of ranks once.
func TestFunctions_RankColumn(t *testing.T) {
	const n = 3000
	s := &Sheet{Name: "S"}
	for i := range n {
		s.Rows = append(s.Rows, Row{Index: i, Cells: []Cell{
			numCell(0, float64(i/2), nil),
			{Column: 7, Formula: fmt.Sprintf("RANK(A%d,$A$1:$A$%d)", i+1, n), NoResult: true},
		}})
	}
	doc := newDoc(s)
	e := newFormulaEval(t.Context(), doc)
	for i := range n {
		v, ok := e.compute([3]int{0, i, 7})
		if want := float64(n - i/2*2 - 1); !ok || v.v.Number != want {
			t.Fatalf("row %d ranks %v, want %v", i+1, v.v.Number, want)
		}
	}
	if e.steps > 20*n {
		t.Errorf("%d ranks took %d steps", n, e.steps)
	}
}

// TestFunctions_TextWork stops the functions of long texts once the context
// does, and counts their results in the budget.
func TestFunctions_TextWork(t *testing.T) {
	var formulas []string
	for range 200 {
		formulas = append(formulas, `UPPER(REPT("a",32767))`)
	}
	doc := functionsDoc(formulas...)
	e := newFormulaEval(t.Context(), doc)
	if _, ok := e.compute([3]int{0, 100, 7}); !ok || e.steps < 32767*2/workPerStep {
		t.Errorf("a text of 32,767 characters took %d steps", e.steps)
	}
	ctx, _, stop := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer stop()
	if _, err := newBuilder(ctx, doc, nil, office.Options{}).applyFormulas(doc); err == nil {
		t.Error("6.5 MB of results fit a budget of 1 MB")
	}
}
