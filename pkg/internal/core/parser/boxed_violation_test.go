package parser

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
)

// TestBoxedOperandsKeepEachViolation asserts that a repeated string whose
// reading records a format violation records it at every occurrence under
// [Parser.WithBoxedOperands], wherever the violation goes: the list, a visitor,
// or the count past the cap.
func TestBoxedOperandsKeepEachViolation(t *testing.T) {
	const repeats = 5
	parser := func() *Parser {
		return NewParser(lexer.NewLexer(ioat.NewBytesReader([]byte("<484><484><484><484><484>"), 0))).WithBoxedOperands()
	}
	run := func(p *Parser) {
		for range repeats {
			if _, err := p.ParseObject(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}

	p := parser().WithFormatChecking()
	run(p)
	if got := len(p.FormatViolations); got != repeats {
		t.Errorf("kept %d violations, want %d", got, repeats)
	}

	visited := 0
	run(parser().WithViolationVisitor(func(error) { visited++ }))
	if visited != repeats {
		t.Errorf("visited %d violations, want %d", visited, repeats)
	}

	p = parser().WithFormatChecking().WithViolationCap(1)
	run(p)
	if got := len(p.FormatViolations) + p.DroppedViolations[ErrHexStringOddDigits]; got != repeats {
		t.Errorf("kept and counted %d violations, want %d", got, repeats)
	}
}
