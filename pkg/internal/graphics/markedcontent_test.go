package graphics

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// TestMarkedContentClosesFromTheTop pins that closing a sequence, and asking
// whether optional content around it is off, reads the innermost sequence alone:
// a page of n nested sequences otherwise costs n² steps to close.
func TestMarkedContentClosesFromTheTop(t *testing.T) {
	t.Parallel()
	m := NewMachine([4]float64{0, 0, 100, 100})
	m.StripArtifacts = true
	m.ActiveOCs["Off"] = false
	run := func(operator string, operands ...ast.PdfObject) {
		t.Helper()
		if err := m.ExecuteOne(t.Context(), content.Operation{Operator: operator, Operands: operands}); err != nil {
			t.Fatal(err)
		}
	}
	run("BMC", ast.PdfName("Artifact"))
	run("BDC", ast.PdfName("OC"), ast.PdfName("Off"))
	for range 8 {
		run("BMC", ast.PdfName("Span"))
	}
	clear(m.MarkedContent[:len(m.MarkedContent)-2])
	run("EMC")
	if !m.Current().SkipExtraction {
		t.Error("closing a sequence read the ones around the innermost")
	}
	if !m.inHiddenOC() {
		t.Error("asking for hidden optional content read the ones around the innermost")
	}
}

// TestMarkedContentFlagsMatchTheStack compares the flags of the innermost
// sequence with a reading of the whole stack, over nestings of artifacts,
// hidden layers and plain sequences under each setting.
func TestMarkedContentFlagsMatchTheStack(t *testing.T) {
	t.Parallel()
	open := []content.Operation{
		{Operator: "BMC", Operands: []ast.PdfObject{ast.PdfName("Span")}},
		{Operator: "BMC", Operands: []ast.PdfObject{ast.PdfName("Artifact")}},
		{Operator: "BDC", Operands: []ast.PdfObject{ast.PdfName("Artifact"), ast.PdfDict{"Type": ast.PdfName("Pagination")}}},
		{Operator: "BDC", Operands: []ast.PdfObject{ast.PdfName("OC"), ast.PdfName("Off")}},
	}
	for settings := range 8 {
		m := NewMachine([4]float64{0, 0, 100, 100})
		m.ActiveOCs["Off"] = false
		m.StripArtifacts, m.KeepPagination, m.IgnoreOCVisibility = settings&1 != 0, settings&2 != 0, settings&4 != 0
		rnd := rand.New(rand.NewPCG(1, uint64(settings)))
		skipped := 0
		for range 400 {
			op := content.Operation{Operator: "EMC"}
			if rnd.IntN(2) == 0 {
				op = open[rnd.IntN(len(open))]
			}
			if err := m.ExecuteOne(t.Context(), op); err != nil {
				t.Fatal(err)
			}
			hidden := slices.ContainsFunc(m.MarkedContent, func(mc MarkedContentState) bool { return mc.IsHiddenOC })
			skip := slices.ContainsFunc(m.MarkedContent, func(mc MarkedContentState) bool {
				return mc.IsHiddenOC && !m.IgnoreOCVisibility || m.stripsArtifact(mc)
			})
			if m.inHiddenOC() != hidden || m.Current().SkipExtraction != skip {
				t.Fatalf("settings %03b, %d sequences open: hidden %v, skipped %v, want %v, %v", settings, len(m.MarkedContent), m.inHiddenOC(), m.Current().SkipExtraction, hidden, skip)
			}
			if skip {
				skipped++
			}
		}
		if (m.StripArtifacts || !m.IgnoreOCVisibility) && skipped == 0 {
			t.Errorf("settings %03b skipped nothing", settings)
		}
	}
}
