package typography

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestFormsThatDrawNothingReadAreNotRun pins that forms that draw each other
// several times are not run for a machine that reads nothing they draw, however
// many times a Do reaches them, and are for one that does.
func TestFormsThatDrawNothingReadAreNotRun(t *testing.T) {
	t.Parallel()
	const page = "BT /F1 12 Tf (A) Tj ET /F Do BT /F1 12 Tf (B) Tj ET"
	record := map[string]func(m *graphics.Machine){
		"path":    func(m *graphics.Machine) { m.RecordPathBoxes = true },
		"image":   func(m *graphics.Machine) { m.RecordImageBoxes = true },
		"shading": func(m *graphics.Machine) { m.RecordShadingBoxes = true },
		"unknown": func(m *graphics.Machine) { m.RecordUnknownOperators = true },
	}
	for name, leaf := range map[string]string{
		"nothing": "", "path": "0 0 9 9 re f", "image": "BI /W 1 /H 1 /BPC 8 /CS /G ID a EI", "shading": "/S sh", "unknown": "BX EX",
	} {
		text, machine, err := runNest(t.Context(), t, nestPDF(page, nestOf(9, leaf)...), models.Limits{}, nil)
		if err != nil || text != "AB" || machine.FormContent != 0 {
			t.Errorf("%s: %q, %v, %d bytes of forms run, want AB and none", name, text, err, machine.FormContent)
		}
		if with := record[name]; with != nil {
			if _, machine, err = runNest(t.Context(), t, nestPDF(page, nestOf(2, leaf)...), models.Limits{}, with); err != nil || machine.FormContent == 0 {
				t.Errorf("%s: no form run for a machine that records it, %v", name, err)
			}
		}
	}
}

// TestFormsAreReadOnceForTheirUse pins that telling what forms draw parses each
// one once and stops on every way they reach each other: a form left unrun
// changes neither the text around it nor its chunks.
func TestFormsAreReadOnceForTheirUse(t *testing.T) {
	t.Parallel()
	const show = "BT /F1 12 Tf 9 9 Td (Z) Tj ET"
	do := func(n int) string { return fmt.Sprintf("/F %d 0 R", nestFirst+n) }
	for name, c := range map[string]struct {
		forms []nestForm
		want  string
		runs  bool
	}{
		"text below textless forms":         {[]nestForm{{"/F Do", do(1)}, {"/F Do", do(2)}, {show, ""}}, "AZB", true},
		"a form that draws itself":          {[]nestForm{{"/F Do", do(0)}}, "AB", true},
		"a cycle with text after it":        {[]nestForm{{"/F Do " + show, do(1)}, {"/F Do", do(0)}}, "AZB", true},
		"a cycle entered from its side":     {[]nestForm{{"/F Do", do(1)}, {"/F Do", do(2)}, {"/F Do " + show, do(1)}}, "AZB", true},
		"names taken from the page":         {[]nestForm{{"/F Do", "none"}}, "AB", true},
		"a form that saves without restore": {[]nestForm{{"q 1 0 0 1 5 5 cm", ""}}, "AB", true},
		"a form that restores too much":     {[]nestForm{{"Q", ""}}, "AB", true},
		"text state alone":                  {[]nestForm{{"q BT /F1 12 Tf 1 2 Td ET Q", ""}}, "AB", false},
		"a name that finds nothing":         {[]nestForm{{"/G Do", ""}}, "AB", false},
	} {
		text, machine, err := runNest(t.Context(), t, nestPDF("BT /F1 12 Tf (A) Tj ET /F Do BT /F1 12 Tf (B) Tj ET", c.forms...), models.Limits{}, nil)
		if err != nil || text != c.want || (machine.FormContent > 0) != c.runs {
			t.Errorf("%s: %q, %v, %d bytes of forms run, want %q, run %t", name, text, err, machine.FormContent, c.want, c.runs)
		}
	}

	leaf := []nestForm{{"/F Do /F Do", do(1)}, {"BT /F1 12 Tf 1 2 Td T* ET", ""}}
	page := "/F Do BT /F1 12 Tf (B) Tj ET"
	_, skipped, err := runNest(t.Context(), t, nestPDF(page, leaf...), models.Limits{}, nil)
	if err != nil || skipped.FormContent != 0 {
		t.Fatalf("%v, %d bytes of forms run, want none", err, skipped.FormContent)
	}
	leaf[1].content += " BX"
	_, run, err := runNest(t.Context(), t, nestPDF(page, leaf...), models.Limits{}, func(m *graphics.Machine) { m.RecordUnknownOperators = true })
	if err != nil || run.FormContent == 0 || run.Chunk != skipped.Chunk {
		t.Errorf("%v, chunk %d after the forms run, %d after they are not", err, run.Chunk, skipped.Chunk)
	}
}

// TestStagedFormUse pins that a form an edit staged is judged by its new
// content, whatever the document keeps for the form it replaces.
func TestStagedFormUse(t *testing.T) {
	t.Parallel()
	staged := map[int]ast.PdfObject{nestFirst + 1: ast.NewStream(ast.PdfDict{
		"Type": ast.PdfName("XObject"), "Subtype": ast.PdfName("Form"),
		"Resources": ast.PdfDict{"Font": ast.PdfDict{"F1": ast.PdfIndirectRef{ObjectNum: 4}}},
	}, []byte("BT /F1 12 Tf (Y) Tj ET"))}
	data := nestPDF("/F Do", nestForm{"/F Do", fmt.Sprintf("/F %d 0 R", nestFirst+1)}, nestForm{})
	doc, err := document.NewDocument(t.Context(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		staged map[int]ast.PdfObject
		want   string
	}{{nil, ""}, {staged, "Y"}, {nil, ""}} {
		if got := formCacheText(t.Context(), t, doc, c.staged); got != c.want {
			t.Errorf("staged %t: %q, want %q", c.staged != nil, got, c.want)
		}
	}
}

// TestTextlessFormsPastMaxFormDepth pins that a form nested past the limit is
// refused though nothing below it draws text.
func TestTextlessFormsPastMaxFormDepth(t *testing.T) {
	t.Parallel()
	refuse := func(m *graphics.Machine) { m.RefuseDeepForms = true }
	data := nestPDF("/F Do", nestOf(4, "")...)
	if _, _, err := runNest(t.Context(), t, data, models.Limits{MaxFormDepth: 3}, refuse); limits.Field(err) != "MaxFormDepth" {
		t.Errorf("4 forms under a limit of 3: %v, want an error naming MaxFormDepth", err)
	}
	if _, _, err := runNest(t.Context(), t, data, models.Limits{MaxFormDepth: 4}, refuse); err != nil {
		t.Errorf("4 forms under a limit of 4: %v", err)
	}
}
