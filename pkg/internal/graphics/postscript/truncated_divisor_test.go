package postscript

import (
	"errors"
	"testing"
)

// TestExecute_DivisorTruncatingToZero divides by operands that are not zero
// but truncate to it: the integer operators report a division by zero.
func TestExecute_DivisorTruncatingToZero(t *testing.T) {
	t.Parallel()

	for _, program := range []string{"{ 3 0.5 idiv }", "{ 3 0.5 mod }", "{ 3 -0.9 idiv }", "{ 3 0 mod }"} {
		if _, err := Execute(nil, []byte(program)); !errors.Is(err, ErrDivisionByZero) {
			t.Errorf("%s = %v, want ErrDivisionByZero", program, err)
		}
	}
}
