package function

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// checksContext ends after a number of checks, so a test places the end of a
// context at each point of a compilation in turn.
type checksContext struct {
	context.Context
	left int
}

func (c *checksContext) Err() error {
	if c.left <= 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

// TestSampledFunction_InputsOfOneSample evaluates a function of the most
// inputs, one sample each: 2^32 corners of the grid, of which one weighs
// anything. Visiting them all takes minutes.
func TestSampledFunction_InputsOfOneSample(t *testing.T) {
	t.Parallel()

	ctx, doc := funcPDF(t, []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		fmt.Sprintf("<< /FunctionType 0 /Domain [%s] /Range [0 1] /Size [%s] /BitsPerSample 8 /Length 1 >>\nstream\n\x33\nendstream",
			strings.Repeat("0 1 ", maxInputs), strings.Repeat("1 ", maxInputs)),
	})
	f, err := New(ctx, doc, ast.PdfIndirectRef{ObjectNum: 3})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	out, err := f.Eval(make([]float64, maxInputs))
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	near(t, out[0], 0.2, "the only sample")
}

// TestNew_CanceledContextReturnsNoDefault ends the context at each check New
// makes: an optional entry left unread fails the call, where an absent one
// takes its default.
func TestNew_CanceledContextReturnsNoDefault(t *testing.T) {
	t.Parallel()

	compile := func(checks int) (float64, error) {
		_, doc := funcPDF(t, []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [] /Count 0 >>",
			"<< /FunctionType 2 /Domain [0 1] /C0 4 0 R /C1 5 0 R /N 1 >>",
			"[ 0.5 ]",
			"[ 0.75 ]",
		})
		f, err := New(&checksContext{Context: context.Background(), left: checks}, doc, ast.PdfIndirectRef{ObjectNum: 3})
		if err != nil {
			return 0, err
		}
		out, err := f.Eval([]float64{1})
		if err != nil {
			t.Fatalf("Eval: %v", err)
		}
		return out[0], nil
	}
	for checks := range 10_000 {
		got, err := compile(checks)
		if err == nil {
			near(t, got, 0.75, fmt.Sprintf("/C1 after %d checks", checks))
			return
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("after %d checks: %v, want context.Canceled", checks, err)
		}
	}
	t.Fatal("New never completes")
}
