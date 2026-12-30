package omml

import "testing"

// TestReadFieldKeepsEveryArgument reads EQ fields that hold more than their
// switch takes: every character a reader would see is drawn.
func TestReadFieldKeepsEveryArgument(t *testing.T) {
	t.Parallel()
	for instr, want := range map[string]string{
		`EQ \f(1,2,3)`:                    "1 2 , 3",
		`EQ \b(a,b)`:                      "( a , b )",
		`EQ \x(a,b)`:                      "a , b",
		`EQ \i\vc\∮(1,2,x)`:               "∮ 1 2 x",
		"EQ\t\\x(a)":                      "a",
		`EQ \o\ac(○,1) \* MERGEFORMAT`:    "○ 1",
		`EQ \x(a) \* MERGEFORMAT \x(b) c`: "a b c",
	} {
		q, err := ReadField(t.Context(), instr, nil, RunStyle{Size: 11})
		if err != nil || q == nil {
			t.Errorf("%s: no equation: %v", instr, err)
			continue
		}
		if got := q.AltText(); got != want {
			t.Errorf("%s reads %q, want %q", instr, got, want)
		}
	}
}
