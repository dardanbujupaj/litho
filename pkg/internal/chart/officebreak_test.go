package chart

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestMeasure_OfficeKeepsJoinedWords breaks chart text under Office's
// rules at spaces and not after a hyphen-minus or a solidus between two
// letters, which LibreOffice's rules break after; a joined word wider than
// the room still breaks.
func TestMeasure_OfficeKeepsJoinedWords(t *testing.T) {
	st := TextStyle{Size: 10, Color: typeset.Black}
	widths := func(rules Rules, s string, maxW float64) []float64 {
		rd := &renderer{ctx: context.Background(), fonts: ahem(t), c: &Chart{Rules: rules}}
		b := rd.measure(s, st, maxW)
		if b == nil {
			t.Fatalf("measure(%q) = nil", s)
		}
		var out []float64
		for _, l := range b.lines {
			out = append(out, math.Round(l.Width))
		}
		return out
	}
	tests := []struct {
		rules Rules
		in    string
		maxW  float64
		want  []float64
	}{
		{OfficeRules, "Investment Banking/Brokerage", 200, []float64{100, 170}},
		{LibreOfficeRules, "Investment Banking/Brokerage", 200, []float64{190, 90}},
		{OfficeRules, "TOTAL YEAR-TO-DATE", 130, []float64{50, 120}},
		{LibreOfficeRules, "TOTAL YEAR-TO-DATE", 130, []float64{110, 70}},
		{OfficeRules, "YEAR-TO-DATE", 90, []float64{80, 40}},
		{OfficeRules, "Weak/\nDissatisfied", 200, []float64{50, 120}},
		{OfficeRules, "Q-3 and Q-4", 200, []float64{110}},
	}
	for _, tc := range tests {
		if got := widths(tc.rules, tc.in, tc.maxW); !slices.Equal(got, tc.want) {
			t.Errorf("rules %d, %q in %g pt: lines %v, want %v", tc.rules, tc.in, tc.maxW, got, tc.want)
		}
	}
}

// TestRender_OfficeCategoryLabelBreaksAtHyphen prints category labels
// wider than the distance between their ticks broken after their hyphen,
// not on one line over their neighbours.
func TestRender_OfficeCategoryLabelBreaksAtHyphen(t *testing.T) {
	c := officeChart(1, 2, 3)
	c.PowerPoint = true
	c.PlotLayout = &ManualLayout{X: 0.1, Y: 0.1, Width: 0.75, Height: 0.6, Inner: true}
	c.Groups[0].Series[0].Categories = Data{Values: strs("Apr-03", "Jun-03", "Sep-03")}
	// Ticks 56 pt apart: "Apr-03" is 60 pt wide in Ahem, "Apr-0" 50 pt.
	c.Axes[0].Style = TextStyle{Size: 10, Color: typeset.Black}
	c.Axes[0].Overlap, c.Axes[0].LabelSkip = true, 1
	_, frags := plotBounds(t, c, typeset.Rect{Width: 224, Height: 200})
	got := texts(frags)
	for _, want := range []string{"Apr-", "Jun-", "Sep-", "03"} {
		if !slices.Contains(got, want) {
			t.Errorf("no line %q in %q", want, got)
		}
	}
}

// TestOfficeHyphenParts breaks a word after each hyphen between two
// letters or digits, not after a sign or a dash of its own.
func TestOfficeHyphenParts(t *testing.T) {
	for in, want := range map[string][]string{
		"Apr-03":       {"Apr-", "03"},
		"YEAR-TO-DATE": {"YEAR-", "TO-", "DATE"},
		"-5":           {"-5"},
		"A--B":         {"A--B"},
		"A-":           {"A-"},
		"":             {""},
	} {
		if got := officeHyphenParts(in); !slices.Equal(got, want) {
			t.Errorf("officeHyphenParts(%q) = %q, want %q", in, got, want)
		}
	}
}
