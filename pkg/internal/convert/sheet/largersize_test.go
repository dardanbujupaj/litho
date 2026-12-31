package sheet

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestConvert_LargerSizeIsReported checks that a cell, a run of one and a
// header whose font asks for more than the largest size say that they print at
// it, and that a cell at that size does not.
func TestConvert_LargerSizeIsReported(t *testing.T) {
	t.Parallel()
	large := &Font{Size: text.MaxFontSize + 1}
	cell := func(size float64, runs ...Run) *Sheet {
		st := &Style{Font: Font{Size: size}}
		return &Sheet{Name: "S", Rows: []Row{{Cells: []Cell{{Value: Value{Kind: Text, Text: "A"}, Style: st, Runs: runs}}}}}
	}
	header := cell(10)
	header.Page = a4()
	header.HeaderFooter.Odd.Header[1] = []Span{{Text: "A", Font: large}}
	for name, tc := range map[string]struct {
		sh   *Sheet
		want bool
	}{
		"cell":    {cell(text.MaxFontSize + 1), true},
		"run":     {cell(10, Run{Text: "A", Font: large}), true},
		"header":  {header, true},
		"largest": {cell(text.MaxFontSize), false},
	} {
		doc := convert(t, newDoc(tc.sh), office.Options{})
		if got := slices.ContainsFunc(doc.Warnings, func(w typeset.Warning) bool { return w.Message == text.LargerSize }); got != tc.want {
			t.Errorf("%s: warnings %+v, want one of the size %v", name, doc.Warnings, tc.want)
		}
	}
}
