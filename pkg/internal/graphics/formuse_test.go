package graphics

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// TestFormUseRun pins that what [FormUse] says of an operator is what running it
// does to a machine: how far it advances the chunk, and each thing it has a
// machine record.
func TestFormUseRun(t *testing.T) {
	t.Parallel()
	operands := map[string]string{
		"'": "(a)", "\"": "0 0 (a)", "Tj": "(a)", "TJ": "[(a)]",
		"Td": "1 2", "TD": "1 2", "Tm": "1 0 0 1 0 0", "Tf": "/F 12", "TL": "12",
		"m": "0 0", "l": "9 9", "re": "0 0 9 9", "sh": "/S", "d0": "9 0", "d1": "9 0 0 0 9 9",
	}
	operators := []string{"Tj", "TJ", "sh", "BX", "EX"}
	for op := range opHandlers {
		// The walk of the forms answers for these three.
		if op != "Do" && op != "q" && op != "Q" {
			operators = append(operators, op)
		}
	}
	for _, op := range operators {
		for _, with := range []string{operands[op], ""} {
			src := strings.TrimSpace(with + " " + op)
			if op == "BI" {
				src = "BI /W 1 /H 1 /BPC 8 /CS /G ID a EI"
			}
			ops, err := content.ParseStreamData(context.Background(), []byte("0 0 9 9 re "+src))
			if err != nil || len(ops) < 2 {
				t.Fatalf("%q: %d operations, %v", src, len(ops), err)
			}
			m := testMachine()
			m.RecordImageBoxes, m.RecordPathBoxes, m.RecordUnknownOperators = true, true, true
			if err := m.Execute(context.Background(), ops); err != nil {
				t.Fatalf("%q: %v", src, err)
			}
			var use FormUse
			for _, op := range ops {
				use.Run(op)
			}
			if use.Chunks != m.Chunk {
				t.Errorf("%q: %d chunks, the machine advances %d", src, use.Chunks, m.Chunk)
			}
			for what, c := range map[string]struct {
				mark     FormMarks
				recorded bool
			}{
				"an image":            {FormPaintsImages, len(m.ImageBoxes()) > 0},
				"a path":              {FormPaintsPaths, len(m.PathBoxes()) > 0},
				"an unknown operator": {FormHoldsUnknown, len(m.UnknownOperators()) > 0},
			} {
				if c.recorded && use.Marks&c.mark == 0 {
					t.Errorf("%q: the machine records %s, and the use has none", src, what)
				}
			}
		}
	}
}

// TestMachineReadsForm pins which forms a machine runs: those that hold what it
// records, and those that nest past the depth its caller allows.
func TestMachineReadsForm(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		ask  func(m *Machine)
		mark FormMarks
	}{
		"text":              {func(m *Machine) { m.IgnoreTextOps = false }, FormShowsText},
		"images":            {func(m *Machine) { m.RecordImageBoxes = true }, FormPaintsImages},
		"paths":             {func(m *Machine) { m.RecordPathBoxes = true }, FormPaintsPaths},
		"shadings":          {func(m *Machine) { m.RecordShadingBoxes = true }, FormPaintsShadings},
		"unknown operators": {func(m *Machine) { m.RecordUnknownOperators = true }, FormHoldsUnknown},
	} {
		m := testMachine()
		m.IgnoreTextOps = true
		use := FormUse{Marks: c.mark, Height: 2}
		if m.ReadsForm(use, 1, 3) {
			t.Errorf("%s: read by a machine that records none", name)
		}
		if !m.ReadsForm(use, 2, 3) {
			t.Errorf("%s: a form nested past the depth is not read", name)
		}
		if !m.ReadsForm(FormUse{Marks: FormAlwaysRuns, Height: 1}, 0, 3) {
			t.Errorf("%s: a form that always runs is not read", name)
		}
		c.ask(m)
		if !m.ReadsForm(use, 1, 3) {
			t.Errorf("%s: not read by a machine that records them", name)
		}
	}
}
