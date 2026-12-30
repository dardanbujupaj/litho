package numfmt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// ordinaryFormats are formats a workbook uses, each with a value of its own.
var ordinaryFormats = []struct {
	name, code string
	v          Value
}{
	{"General", "General", Value{Number: 1234.5678}},
	{"GeneralInt", "General", Value{Number: 42}},
	{"0", "0", Value{Number: 1234.5}},
	{"0.00", "0.00", Value{Number: 1234.5678}},
	{"thousands", "#,##0.00", Value{Number: 1234567.891}},
	{"percent", "0%", Value{Number: 0.1234}},
	{"accounting", `_($* #,##0.00_);_($* (#,##0.00);_($* "-"??_);_(@_)`, Value{Number: 1234.5}},
	{"date", "dd/mm/yyyy", Value{Number: 45252}},
	{"datetime", "d mmmm yyyy hh:mm:ss", Value{Number: 45252.684}},
	{"text", "@", Value{Kind: Text, Text: "a label of a cell"}},
	{"fraction", "# ??/??", Value{Number: 1234.567}},
	{"scientific", "0.00E+00", Value{Number: 1234.5678}},
}

// TestApply_AllocatesTheTextAlone formats an ordinary value with one
// allocation, its text, and a second one for its blanks under Excel's rules:
// what the code decides is read once, by [Parse].
func TestApply_AllocatesTheTextAlone(t *testing.T) {
	for _, tt := range ordinaryFormats {
		f, err := Parse(tt.code)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range []*Format{f, f.Excel(), f.Excel().WithLocale(models.LocaleDeDE)} {
			want := 1.0
			if len(f.Apply(tt.v).Blanks) > 0 {
				want = 2
			}
			if got := testing.AllocsPerRun(100, func() { f.Apply(tt.v) }); got > want {
				t.Errorf("%s of %v: %v allocations, want %v at most", tt.code, tt.v, got, want)
			}
		}
	}
}

func BenchmarkFormat(b *testing.B) {
	for _, tt := range ordinaryFormats {
		f, err := Parse(tt.code)
		if err != nil {
			b.Fatal(err)
		}
		for _, v := range []struct {
			name string
			f    *Format
		}{{"calc", f}, {"excel", f.Excel()}, {"de", f.Excel().WithLocale(models.LocaleDeDE)}} {
			b.Run(tt.name+"/"+v.name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					v.f.Apply(tt.v)
				}
			})
		}
	}
}
